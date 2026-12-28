package provider

import (
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func unit(t *testing.T, steps ...resource.TestStep) {
	t.Helper()
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: steps})
}

// Several grants on one node in one apply, next to a binding of someone else and to writers that interfere.
func TestUnitIAMMember(t *testing.T) {
	f := newFake(t)
	foreign := map[string]any{"role": "roles/ipam.allocator", "members": []any{map[string]any{"type": "user", "id": fakeID(800), "display": "ada@example.com"}}}
	grant := func(n int) string {
		return fmt.Sprintf(`
resource "cloudipam_org" "o" {
  name        = "acme"
  hyperscaler = "aws"
}
resource "cloudipam_iam_member" "m" {
  count         = %d
  resource_kind = "org"
  resource_id   = cloudipam_org.o.id
  role          = count.index %% 2 == 0 ? "roles/ipam.allocator" : "roles/ipam.viewer"
  member_type   = "serviceAccount"
  member_id     = "00000000-0000-4000-8000-0000000007${format("%%02d", count.index)}"
}`, n)
	}
	members := func() (n int, foreignKept bool) {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, o := range f.all("policy:org/") {
			for _, b := range objects(o["bindings"]) {
				ms := objects(b["members"])
				n += len(ms)
				for _, m := range ms {
					foreignKept = foreignKept || m["id"] == fakeID(800) && b["role"] == "roles/ipam.allocator"
				}
			}
		}
		return n, foreignKept
	}
	want := func(n int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if got, kept := members(); got != n || !kept {
				return fmt.Errorf("%d members, foreign kept %v; want %d", got, kept, n)
			}
			return nil
		}
	}
	var org string
	unit(t,
		resource.TestStep{Config: grant(0), Check: func(s *terraform.State) error {
			org = s.RootModule().Resources["cloudipam_org.o"].Primary.ID
			f.objs["policy:org/"+org] = map[string]any{"bindings": []any{foreign}}
			f.conflicts = 2 // adds two foreign viewers
			return nil
		}},
		resource.TestStep{Config: grant(8), Check: want(11)},
		resource.TestStep{Config: grant(3), Check: want(6)},
		// removed elsewhere: planned again
		resource.TestStep{PreConfig: func() { f.objs["policy:org/"+org] = map[string]any{"bindings": []any{foreign}} }, Config: grant(3),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("cloudipam_iam_member.m[1]", plancheck.ResourceActionCreate)}},
			Check:            want(4)},
		resource.TestStep{Config: grant(0), Check: want(1)},
	)
	for _, r := range f.requests("PUT", "/v1/iam/policy") {
		if r.Body["etag"] == nil || r.Body["etag"] == "" {
			t.Errorf("PUT without an etag overwrites the changes of others: %+v", r.Body)
		}
	}
}

func TestUnitIAMMemberRootAndErrors(t *testing.T) {
	newFake(t)
	cfg := func(kind, node, role string) string {
		if node != "" {
			node = "resource_id = \"" + node + "\"\n"
		}
		return fmt.Sprintf("resource \"cloudipam_iam_member\" \"m\" {\nresource_kind = %q\n%srole = %q\nmember_type = \"group\"\nmember_id = %q\n}", kind, node, role, fakeID(1))
	}
	unit(t,
		resource.TestStep{Config: cfg("root", fakeID(1), "roles/ipam.viewer"), ExpectError: regexp.MustCompile(`root has no id`)},
		resource.TestStep{Config: cfg("org", "", "roles/ipam.viewer"), ExpectError: regexp.MustCompile(`resource_id is required`)},
		resource.TestStep{Config: cfg("root", "", "viewer"), ExpectError: regexp.MustCompile(`is not a role id`)},
		resource.TestStep{Config: cfg("org", fakeID(77), "roles/ipam.viewer"), ExpectError: regexp.MustCompile(`there is no org`)},
		resource.TestStep{Config: cfg("root", "", "roles/ipam.viewer"),
			Check: resource.TestCheckResourceAttr("cloudipam_iam_member.m", "id", "root/roles/ipam.viewer/group/"+fakeID(1))},
		resource.TestStep{ResourceName: "cloudipam_iam_member.m", ImportState: true, ImportStateVerify: true},
		resource.TestStep{ResourceName: "cloudipam_iam_member.m", ImportState: true, ImportStateId: "org/roles/ipam.viewer/group/x", ExpectError: regexp.MustCompile(`Import failed`)},
	)
}

// A node deleted elsewhere takes its bindings with it, also for a token that is not a super admin (403 instead of 404).
func TestUnitIAMMemberOfDeletedNode(t *testing.T) {
	f := newFake(t)
	f.readable = map[string]bool{"root": true}
	cfg := `
resource "cloudipam_org" "o" {
  name        = "acme"
  hyperscaler = "aws"
}
resource "cloudipam_iam_member" "m" {
  resource_kind = "org"
  resource_id   = cloudipam_org.o.id
  role          = "roles/ipam.viewer"
  member_type   = "group"
  member_id     = "` + fakeID(5) + `"
}`
	var org string
	unit(t,
		resource.TestStep{Config: cfg, Check: func(s *terraform.State) error {
			org = s.RootModule().Resources["cloudipam_org.o"].Primary.ID
			return nil
		}},
		resource.TestStep{ResourceName: "cloudipam_iam_member.m", ImportState: true, ImportStateVerify: true},
		resource.TestStep{PreConfig: func() { f.remove(org) }, Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction("cloudipam_iam_member.m", plancheck.ResourceActionCreate)}}},
	)
}

func TestUnitGroupMappings(t *testing.T) {
	f := newFake(t)
	cfg := func(mappings string) string {
		return "resource \"cloudipam_group\" \"g\" {\n  name = \"network\"\n" + mappings + "\n}"
	}
	entry := func(group string) string { return `{ provider_id = "entra", external_group = "` + group + `" }` }
	n := func(n string) resource.TestCheckFunc {
		return resource.TestCheckResourceAttr("cloudipam_group.g", "mappings.#", n)
	}
	unit(t,
		resource.TestStep{Config: cfg("mappings = [" + entry("a") + "]"), Check: n("1")},
		resource.TestStep{Config: cfg("mappings = [" + entry("b") + "," + entry("c") + "]"), Check: n("2")},
		resource.TestStep{ResourceName: "cloudipam_group.g", ImportState: true, ImportStateVerify: true},
		resource.TestStep{Config: cfg(""), PlanOnly: true}, // left out: kept
		resource.TestStep{Config: cfg("description = \"x\""), Check: n("2")},
		resource.TestStep{Config: cfg("mappings = []"), Check: n("0")},
	)
	post := f.requests("POST", "/v1/iam/groups")
	if want := []any{map[string]any{"provider": "entra", "external_group": "a"}}; !reflect.DeepEqual(post[0].Body["mappings"], want) {
		t.Errorf("mappings sent = %v, want %v", post[0].Body["mappings"], want)
	}
}

func TestUnitTokenRenewal(t *testing.T) {
	f := newFake(t)
	cfg := func(life, renew string) string {
		return `
resource "cloudipam_service_account" "sa" { name = "sa-ci" }
resource "cloudipam_service_account_token" "t" {
  service_account_id = cloudipam_service_account.sa.id
  name               = "ci"
` + life + "\n" + renew + `
  lifecycle { create_before_destroy = true }
}`
	}
	var first string
	remember := func(s *terraform.State) error {
		first = s.RootModule().Resources["cloudipam_service_account_token.t"].Primary.ID
		return nil
	}
	action := func(a plancheck.ResourceActionType) resource.ConfigPlanChecks {
		return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("cloudipam_service_account_token.t", a)}}
	}
	unit(t,
		resource.TestStep{Config: cfg("", "renew_before_days = 90"), ExpectError: regexp.MustCompile(`smaller\s+than\s+the\s+lifetime\s+of\s+90`)},
		resource.TestStep{Config: cfg("expires_in_days = 366", ""), ExpectError: regexp.MustCompile(`between 1 and 365`)},
		resource.TestStep{Config: cfg("", ""), Check: remember},
		resource.TestStep{Config: cfg("", "renew_before_days = 30"), ConfigPlanChecks: action(plancheck.ResourceActionUpdate),
			Check: func(s *terraform.State) error {
				if id := s.RootModule().Resources["cloudipam_service_account_token.t"].Primary.ID; id != first {
					return fmt.Errorf("setting renew_before_days replaced the token")
				}
				return nil
			}},
		resource.TestStep{Config: cfg("", "renew_before_days = 30"), PlanOnly: true}, // 90 days left
		resource.TestStep{PreConfig: func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.objs["token:"+first]["expires_at"] = time.Now().Add(29 * 24 * time.Hour).UTC().Format(time.RFC3339)
		}, Config: cfg("", "renew_before_days = 30"), ConfigPlanChecks: action(plancheck.ResourceActionReplace)},
		resource.TestStep{Config: cfg("", "renew_before_days = 30"), PlanOnly: true},
	)
	f.mu.Lock()
	defer f.mu.Unlock()
	var order []string
	for _, r := range f.reqs {
		if strings.Contains(r.URI, "/tokens") && r.Method != "GET" {
			order = append(order, r.Method)
		}
	}
	if want := []string{"POST", "POST", "DELETE", "DELETE"}; !reflect.DeepEqual(order, want) {
		t.Errorf("requests %v, want %v: the old token must work until the new one exists", order, want)
	}
}

func TestUnitUser(t *testing.T) {
	f := newFake(t)
	cfg := func(attrs string) string { return "resource \"cloudipam_user\" \"u\" {\n" + attrs + "\n}" }
	const base = "provider_id = \"entra\"\nemail = \"Ada@example.com\"\n"
	var id string
	attr := func(k, v string) resource.TestCheckFunc {
		return resource.TestCheckResourceAttr("cloudipam_user.u", k, v)
	}
	unit(t,
		resource.TestStep{Config: cfg(`email = "ada@example.com"`), ExpectError: regexp.MustCompile(`Missing invitation`)},
		resource.TestStep{Config: cfg(base + "invite = true"), ExpectError: regexp.MustCompile(`Invalid invitation`)},
		resource.TestStep{Config: cfg("email = \"ada@example.com\"\ninvite = true\nexternal_subject = \"x\""), ExpectError: regexp.MustCompile(`Invalid external subject`)},
		resource.TestStep{Config: cfg(`email = "ada"`), ExpectError: regexp.MustCompile(`not an email address`)},
		resource.TestStep{Config: cfg(base + "disabled = true"), Check: resource.ComposeTestCheckFunc(attr("disabled", "true"), attr("display_name", ""),
			func(s *terraform.State) error {
				id = s.RootModule().Resources["cloudipam_user.u"].Primary.ID
				return nil
			})},
		resource.TestStep{ResourceName: "cloudipam_user.u", ImportState: true, ImportStateVerify: true},
		// the first sign-in fills in the subject, the name and the provider's spelling of the address
		resource.TestStep{PreConfig: func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			o := f.objs["user:"+id]
			o["external_subject"], o["display_name"], o["email"] = "oid-1", "Ada", "ada@example.com"
		}, Config: cfg(base + "disabled = true"), PlanOnly: true},
		resource.TestStep{Config: cfg(base + "is_super_admin = true"), Check: resource.ComposeTestCheckFunc(attr("disabled", "false"), attr("is_super_admin", "true"),
			attr("external_subject", "oid-1"), attr("display_name", "Ada"))},
		resource.TestStep{Config: cfg("email = \"bob@example.com\"\ninvite = true"), Check: attr("provider_id", "local")},
		resource.TestStep{ResourceName: "cloudipam_user.u", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"invite"}},
		resource.TestStep{Config: cfg(`email = "bob@example.com"`), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction("cloudipam_user.u", plancheck.ResourceActionUpdate)}}},
	)
	if p := f.requests("PATCH", "/v1/iam/users/"); len(p) != 2 || !reflect.DeepEqual(p[1].Body, map[string]any{"disabled": false, "is_super_admin": true}) {
		t.Errorf("user PATCH = %+v", p)
	}
}

// Several targets change in one apply together with other settings; a foreign target stays.
func TestUnitWebhook(t *testing.T) {
	f := newFake(t)
	f.objs["settings"] = map[string]any{"revision": 1.0, "audit_retention_days": 400.0, "protect_new_blocks": true, "elastic_index": "x", "managed_fields": []any{}, "webhooks": []any{
		map[string]any{"name": "theirs", "kind": "slack", "url_env": "IPAM_WEBHOOK_THEIRS", "secret_env": nil, "events": []any{}, "enabled": true, "status": map[string]any{"failed_total": 1}}}}
	cfg := func(n, days int) string {
		return fmt.Sprintf(`
resource "cloudipam_settings" "s" { audit_retention_days = %d }
resource "cloudipam_webhook" "w" {
  count   = %d
  name    = "ops-${count.index}"
  kind    = "slack"
  url_env = "IPAM_WEBHOOK_OPS"
  events  = ["alert.firing"]
}
resource "cloudipam_webhook" "mail" {
  name       = "mail"
  kind       = "email"
  recipients = ["ops@example.com"]
}`, days, n)
	}
	want := func(n int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			hooks := objects(f.objs["settings"]["webhooks"])
			if i := webhookIndex(hooks, "theirs"); len(hooks) != n || i < 0 || hooks[i]["url_env"] != "IPAM_WEBHOOK_THEIRS" {
				return fmt.Errorf("targets on the server: %v", hooks)
			}
			return nil
		}
	}
	digest := func(want any) resource.TestCheckFunc {
		return func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			hooks := objects(f.objs["settings"]["webhooks"])
			if h := hooks[webhookIndex(hooks, "x")]; h["digest"] != want {
				return fmt.Errorf("digest on the server: %v, want %v", h["digest"], want)
			}
			return nil
		}
	}
	one := func(attrs string) string {
		return "resource \"cloudipam_webhook\" \"x\" {\nname = \"x\"\n" + attrs + "\n}"
	}
	unit(t,
		resource.TestStep{Config: one("kind = \"json\"\nurl_env = \"IPAM_WEBHOOK_X\""), ExpectError: regexp.MustCompile(`secret_env\s+is\s+required`)},
		resource.TestStep{Config: one(`kind = "email"`), ExpectError: regexp.MustCompile(`recipients\s+is\s+required`)},
		resource.TestStep{Config: one(`kind = "slack"`), ExpectError: regexp.MustCompile(`url_env\s+is\s+required`)},
		resource.TestStep{Config: one("kind = \"slack\"\nurl_env = \"IPAM_WEBHOOK_X\"\nrecipients = [\"a@b.c\"]"), ExpectError: regexp.MustCompile(`recipients\s+is\s+not\s+allowed`)},
		resource.TestStep{Config: strings.ReplaceAll(one("kind = \"slack\"\nurl_env = \"IPAM_WEBHOOK_X\""), `name = "x"`, `name = "theirs"`), ExpectError: regexp.MustCompile(`exists\s+already`)},
		resource.TestStep{Config: cfg(6, 30), Check: want(8)},
		resource.TestStep{ResourceName: "cloudipam_webhook.mail", ImportState: true, ImportStateVerify: true},
		resource.TestStep{Config: cfg(2, 60), Check: want(4)},
		resource.TestStep{PreConfig: func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.objs["settings"]["webhooks"] = f.objs["settings"]["webhooks"].([]any)[:1]
		}, Config: cfg(2, 60), Check: want(4)},
		resource.TestStep{PreConfig: func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.objs["settings"]["managed_fields"] = []any{"webhooks"}
		}, Config: cfg(3, 60), ExpectError: regexp.MustCompile(`the\s+deployment\s+sets\s+the\s+webhooks`)},
		resource.TestStep{PreConfig: func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.objs["settings"]["managed_fields"] = []any{}
		}, Config: cfg(0, 60), Check: want(2)},
		// A field that only the server knows survives an update.
		resource.TestStep{PreConfig: func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			hooks := objects(f.objs["settings"]["webhooks"])
			hooks[webhookIndex(hooks, "mail")]["later"] = true
		}, Config: strings.ReplaceAll(cfg(0, 60), "ops@example.com", "noc@example.com"), Check: func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			hooks := objects(f.objs["settings"]["webhooks"])
			if h := hooks[webhookIndex(hooks, "mail")]; h["later"] != true || h["digest"] != nil || !slices.Equal(jsonStrings(h["recipients"]), []string{"noc@example.com"}) {
				return fmt.Errorf("target on the server: %v", h)
			}
			return nil
		}},
		resource.TestStep{Config: one("kind = \"slack\"\nurl_env = \"IPAM_WEBHOOK_X\"\ndigest = true"), ExpectError: regexp.MustCompile(`digest\s+is\s+not\s+allowed`)},
		resource.TestStep{Config: one("kind = \"email\"\nrecipients = [\"a@b.c\"]\ndigest = true"), Check: digest(true)},
		resource.TestStep{ResourceName: "cloudipam_webhook.x", ImportState: true, ImportStateVerify: true},
		// Taking it out turns it off, and the field is left out for older servers.
		resource.TestStep{Config: one("kind = \"email\"\nrecipients = [\"a@b.c\"]"), Check: digest(nil)},
	)
}

func TestUnitListData(t *testing.T) {
	f := newFake(t)
	cfg := func(filter string) string {
		return `
resource "cloudipam_org" "o" {
  name        = "acme"
  hyperscaler = "aws"
}
resource "cloudipam_block" "b" {
  count  = 3
  org_id = cloudipam_org.o.id
  name   = "b${count.index}"
  cidr   = "10.${count.index}.0.0/16"
  labels = { team = "payments" }
}
data "cloudipam_orgs" "all" { depends_on = [cloudipam_org.o] }
data "cloudipam_stages" "none" { block_id = cloudipam_block.b[0].id }
data "cloudipam_blocks" "all" {
  org_id     = cloudipam_org.o.id
  depends_on = [cloudipam_block.b]
` + filter + `
}
data "cloudipam_block" "one" { id = cloudipam_block.b[1].id }
output "same" { value = anytrue([for b in data.cloudipam_blocks.all.blocks : b == data.cloudipam_block.one]) }`
	}
	unit(t,
		resource.TestStep{Config: cfg("labels = { team = \"payments\", env = \"prod\" }\nfamily = \"ipv4\""), Check: resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttr("data.cloudipam_blocks.all", "blocks.#", "3"),
			resource.TestCheckResourceAttr("data.cloudipam_orgs.all", "orgs.0.name", "acme"),
			resource.TestCheckResourceAttr("data.cloudipam_stages.none", "stages.#", "0"),
			resource.TestCheckOutput("same", "true"),
		)},
		resource.TestStep{Config: cfg(`labels = { team = "a,b" }`), ExpectError: regexp.MustCompile(`cannot filter by the label`)},
	)
	if len(f.requests("GET", "/v1/orgs/"+fakeID(1)+"/blocks?family=ipv4&label=env%3Dprod%2Cteam%3Dpayments&limit=500")) == 0 {
		t.Error("the filters were not sent to the server")
	}
}

func TestUnitIAMData(t *testing.T) {
	f := newFake(t)
	for i, u := range [][2]string{{"entra", "ada@example.com"}, {"local", "ada@example.com"}, {"local", "bob@example.com"}} {
		f.objs[fmt.Sprintf("user:%d", i)] = map[string]any{"id": fakeID(i), "provider": u[0], "email": u[1], "display_name": "", "groups": []any{map[string]any{"id": fakeID(50), "name": "g"}}}
	}
	f.objs["role:roles/ipam.viewer"] = map[string]any{}
	f.objs["role:ipam.viewer"] = map[string]any{"id": "roles/ipam.viewer", "title": "Viewer", "description": "", "builtin": true, "permissions": []any{"ipam.orgs.get"}}
	f.objs["group:"+fakeID(50)] = map[string]any{"id": fakeID(50), "name": "network", "display_name": "", "description": "", "members": groupMembers([]any{fakeID(1)}, nil),
		"mappings": []any{map[string]any{"provider": "entra", "external_group": "x"}}}
	f.objs["sa:"+fakeID(60)] = map[string]any{"id": fakeID(60), "name": "sa-ci", "disabled": true}
	unit(t,
		resource.TestStep{Config: `
data "cloudipam_user" "bob" { email = "Bob@example.com" }
data "cloudipam_user" "ada" {
  email       = "ada@example.com"
  provider_id = "local"
}
data "cloudipam_group" "g" { name = "network" }
data "cloudipam_group" "byid" { id = data.cloudipam_group.g.id }
data "cloudipam_service_account" "sa" { name = "sa-ci" }
data "cloudipam_role" "viewer" { id = "roles/ipam.viewer" }`, Check: resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttr("data.cloudipam_user.bob", "id", fakeID(2)),
			resource.TestCheckResourceAttr("data.cloudipam_user.bob", "group_ids.#", "1"),
			resource.TestCheckResourceAttr("data.cloudipam_user.ada", "provider_id", "local"),
			resource.TestCheckResourceAttr("data.cloudipam_group.byid", "members.#", "2"),
			resource.TestCheckResourceAttr("data.cloudipam_group.byid", "mappings.0.provider_id", "entra"),
			resource.TestCheckResourceAttr("data.cloudipam_service_account.sa", "disabled", "true"),
			resource.TestCheckResourceAttr("data.cloudipam_role.viewer", "builtin", "true"),
			resource.TestCheckResourceAttr("data.cloudipam_role.viewer", "permissions.#", "1"),
		)},
		resource.TestStep{Config: `data "cloudipam_user" "x" { email = "ada@example.com" }`, ExpectError: regexp.MustCompile(`2 objects of the type user`)},
		resource.TestStep{Config: `data "cloudipam_user" "x" { email = "eve@example.com" }`, ExpectError: regexp.MustCompile(`no user with the email`)},
		resource.TestStep{Config: `data "cloudipam_group" "x" {}`, ExpectError: regexp.MustCompile(`Set exactly one of id and name`)},
		resource.TestStep{Config: `data "cloudipam_role" "x" { id = "roles/custom.none" }`, ExpectError: regexp.MustCompile(`no role with the id`)},
	)
}

// The token of an ephemeral resource stays out of the state and is revoked. A refused revocation does not fail the run.
func TestUnitEphemeralToken(t *testing.T) {
	for _, refused := range []bool{false, true} {
		f := newFake(t)
		f.keepTokens = refused
		f.objs["sa:"+fakeID(60)] = map[string]any{"id": fakeID(60), "name": "sa-ci", "disabled": false}
		resource.UnitTest(t, resource.TestCase{
			TerraformVersionChecks:   ephemeralTools,
			ProtoV6ProviderFactories: factories,
			Steps: []resource.TestStep{{Config: `
ephemeral "cloudipam_service_account_token" "run" {
  service_account_id = "` + fakeID(60) + `"
}
resource "cloudipam_org" "o" {
  name        = "acme"
  hyperscaler = "aws"
}`, Check: func(s *terraform.State) error {
				if strings.Contains(fmt.Sprint(s), "ipam_t_secret") {
					return fmt.Errorf("the token is in the state")
				}
				return nil
			}}},
		})
		posts, deletes := f.requests("POST", "/v1/iam/service-accounts/"), f.requests("DELETE", "/v1/iam/service-accounts/")
		if len(posts) == 0 || len(posts) != len(deletes) || posts[0].Body["expires_in_days"] != 1.0 {
			t.Errorf("%d tokens created, %d revoked, first request %+v", len(posts), len(deletes), posts)
		}
	}
}
