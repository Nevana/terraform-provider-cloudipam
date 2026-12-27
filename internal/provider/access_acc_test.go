package provider

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

const accAccessBase = `
resource "cloudipam_identity_provider" "idp" {
  id                = "tfacc-gitlab"
  kind              = "gitlab"
  display_name      = "GitLab"
  issuer            = "https://gitlab.com"
  client_id         = "x"
  client_secret_env = "IPAM_OIDC_X"
  enabled           = false
}
resource "cloudipam_user" "ada" {
  provider_id = cloudipam_identity_provider.idp.id
  email       = "Ada@tfacc.example.com"
}
resource "cloudipam_group" "g" {
  name     = "tfacc-access"
  members  = [cloudipam_user.ada.id]
  mappings = [{ provider_id = cloudipam_identity_provider.idp.id, external_group = "network" }]
}
resource "cloudipam_service_account" "sa" {
  name = "sa-tfacc-access"
}
resource "cloudipam_org" "o" {
  name             = "tfacc-access"
  hyperscaler      = "aws"
  recursive_delete = true
}
resource "cloudipam_block" "b" {
  count  = 3
  org_id = cloudipam_org.o.id
  name   = "b${count.index}"
  cidr   = "10.${count.index}.0.0/16"

  deletion_protection = false

  labels = { team = count.index == 0 ? "ops" : "payments" }
}
`

// Users, grants, lists and lookups against a real cloudipam.
func TestAccAccess(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC=1 to run against a cloudipam server")
	}
	const grants = `
resource "cloudipam_iam_member" "owner" {
  resource_kind = "org"
  resource_id   = cloudipam_org.o.id
  role          = "roles/ipam.owner"
  member_type   = "serviceAccount"
  member_id     = cloudipam_service_account.sa.id
}
resource "cloudipam_iam_member" "root" {
  resource_kind = "root"
  role          = "roles/ipam.viewer"
  member_type   = "group"
  member_id     = cloudipam_group.g.id
}
resource "cloudipam_iam_member" "many" {
  count         = 3
  resource_kind = "block"
  resource_id   = cloudipam_block.b[0].id
  role          = ["roles/ipam.viewer", "roles/ipam.editor", "roles/ipam.allocator"][count.index]
  member_type   = "user"
  member_id     = cloudipam_user.ada.id
}
`
	const reads = `
data "cloudipam_user" "ada" {
  email       = "ada@tfacc.example.com"
  provider_id = "tfacc-gitlab"
  depends_on  = [cloudipam_user.ada]
}
data "cloudipam_group" "g" {
  name       = "tfacc-access"
  depends_on = [cloudipam_group.g]
}
data "cloudipam_service_account" "sa" {
  name       = "sa-tfacc-access"
  depends_on = [cloudipam_service_account.sa]
}
data "cloudipam_role" "viewer" { id = "roles/ipam.viewer" }
data "cloudipam_blocks" "payments" {
  org_id     = cloudipam_org.o.id
  labels     = { team = "payments" }
  family     = "ipv4"
  depends_on = [cloudipam_block.b]
}
data "cloudipam_blocks" "second" {
  org_id     = cloudipam_org.o.id
  search     = "10.1.2.0/24"
  depends_on = [cloudipam_block.b]
}
data "cloudipam_orgs" "o" {
  search      = "tfacc-access"
  hyperscaler = "aws"
  depends_on  = [cloudipam_org.o]
}
data "cloudipam_stages" "none" {
  block_id   = cloudipam_block.b[0].id
  stage_type = "prod"
  family     = "ipv6"
}
`
	var org, sa string
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{
		{Config: accAccessBase + grants + reads, Check: resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttrPair("data.cloudipam_user.ada", "id", "cloudipam_user.ada", "id"),
			resource.TestCheckResourceAttrPair("data.cloudipam_group.g", "id", "cloudipam_group.g", "id"),
			resource.TestCheckResourceAttr("data.cloudipam_group.g", "mappings.0.external_group", "network"),
			resource.TestCheckResourceAttrPair("data.cloudipam_service_account.sa", "id", "cloudipam_service_account.sa", "id"),
			resource.TestCheckResourceAttr("data.cloudipam_role.viewer", "builtin", "true"),
			resource.TestCheckResourceAttr("data.cloudipam_blocks.payments", "blocks.#", "2"),
			resource.TestCheckResourceAttr("data.cloudipam_blocks.second", "blocks.#", "1"),
			resource.TestCheckResourceAttr("data.cloudipam_blocks.second", "blocks.0.name", "b1"),
			resource.TestCheckResourceAttr("data.cloudipam_orgs.o", "orgs.#", "1"),
			resource.TestCheckResourceAttr("data.cloudipam_stages.none", "stages.#", "0"),
			func(s *terraform.State) error {
				org, sa = s.RootModule().Resources["cloudipam_org.o"].Primary.ID, s.RootModule().Resources["cloudipam_service_account.sa"].Primary.ID
				return nil
			},
		)},
		{ResourceName: "cloudipam_iam_member.owner", ImportState: true, ImportStateVerify: true},
		{ResourceName: "cloudipam_iam_member.root", ImportState: true, ImportStateVerify: true},
		{ResourceName: "cloudipam_user.ada", ImportState: true, ImportStateVerify: true},
		{ResourceName: "cloudipam_group.g", ImportState: true, ImportStateVerify: true},
		// an owner of the org who is no super admin can grant roles there
		{PreConfig: func() { grantAsOwner(t, org, sa) }, Config: accAccessBase + grants, PlanOnly: true},
		{Config: accAccessBase, Check: func(*terraform.State) error {
			c := newClient(os.Getenv("CLOUDIPAM_URL"), os.Getenv("CLOUDIPAM_TOKEN"), "test", nil)
			r := iamMemberResource{iamBase{c}}
			b, _, err := r.policy(context.Background(), iamMemberModel{ResourceKind: str(map[string]any{"k": "org"}, "k"), ResourceID: str(map[string]any{"k": org}, "k")})
			if err != nil || len(b) != 0 {
				return fmt.Errorf("bindings left on the org: %v %v", b, err)
			}
			return nil
		}},
	}})
}

// grantAsOwner grants and revokes a role with a token of the service account.
func grantAsOwner(t *testing.T, org, sa string) {
	t.Helper()
	ctx := context.Background()
	admin := newClient(os.Getenv("CLOUDIPAM_URL"), os.Getenv("CLOUDIPAM_TOKEN"), "test", nil)
	obj, err := admin.do(ctx, "POST", tokensPath(sa), map[string]any{"name": "t", "expires_in_days": 1}, 0)
	if err != nil {
		t.Fatal(err)
	}
	r := iamMemberResource{iamBase{newClient(os.Getenv("CLOUDIPAM_URL"), obj["token"].(string), "test", nil)}}
	v := func(s string) map[string]any { return map[string]any{"v": s} }
	m := iamMemberModel{ResourceKind: str(v("org"), "v"), ResourceID: str(v(org), "v"), Role: str(v("roles/ipam.viewer"), "v"),
		MemberType: str(v("serviceAccount"), "v"), MemberID: str(v(sa), "v")}
	for _, add := range []bool{true, false} {
		if err := r.change(ctx, m, add); err != nil {
			t.Fatalf("add %v: %v", add, err)
		}
	}
	if _, err := r.c.do(ctx, "GET", "/v1/iam/users?q="+url.QueryEscape("tfacc"), nil, 0); err != nil {
		t.Fatalf("an owner may list users: %v", err)
	}
}

func TestAccWebhook(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC=1 to run against a cloudipam server")
	}
	cfg := func(enabled bool, extra string) string {
		return fmt.Sprintf(`
resource "cloudipam_webhook" "w" {
  count   = 4
  name    = "tfacc-${count.index}"
  kind    = "slack"
  url_env = "IPAM_WEBHOOK_TFACC"
  events  = ["alert.firing", "alert.resolved"]
  enabled = %t
}
resource "cloudipam_webhook" "json" {
  name       = "tfacc-json"
  kind       = "json"
  url_env    = "IPAM_WEBHOOK_TFACC"
  secret_env = "IPAM_WEBHOOK_TFACC_SECRET"
}
%s`, enabled, extra)
	}
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{
		{Config: cfg(true, ""), Check: resource.TestCheckResourceAttr("cloudipam_webhook.w.3", "events.#", "2")},
		{Config: cfg(false, ""), Check: resource.TestCheckResourceAttr("cloudipam_webhook.w.0", "enabled", "false")},
		{ResourceName: "cloudipam_webhook.json", ImportState: true, ImportStateVerify: true},
		{Config: cfg(false, `
resource "cloudipam_webhook" "again" {
  name    = "tfacc-json"
  kind    = "slack"
  url_env = "IPAM_WEBHOOK_TFACC"
}`), ExpectError: regexp.MustCompile(`exists\s+already`)},
	}})
}

// The ephemeral token is revoked when the run ends. The test framework serves all configurations of the provider from one
// process, so the token cannot sign a second one in here.
func TestAccEphemeralToken(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC=1 to run against a cloudipam server")
	}
	base := `
resource "cloudipam_service_account" "sa" {
  name = "sa-tfacc-ephemeral"
}`
	resource.Test(t, resource.TestCase{
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{Config: base}, {ExpectNonEmptyPlan: opensCount, Config: base + `
ephemeral "cloudipam_service_account_token" "run" {
  service_account_id = cloudipam_service_account.sa.id
}
`, Check: func(s *terraform.State) error {
			id := s.RootModule().Resources["cloudipam_service_account.sa"].Primary.ID
			c := newClient(os.Getenv("CLOUDIPAM_URL"), os.Getenv("CLOUDIPAM_TOKEN"), "test", nil)
			tokens, err := listAll(context.Background(), c, tokensPath(id), nil)
			if err != nil || len(tokens) != 0 {
				return fmt.Errorf("tokens left: %v %v", tokens, err)
			}
			return nil
		}}},
	})
}

// opensCount: OpenTofu lists an opened ephemeral resource among the changes of a plan, which the test framework takes
// for a change.
var opensCount = os.Getenv("TF_ACC_PROVIDER_HOST") == "registry.opentofu.org"
