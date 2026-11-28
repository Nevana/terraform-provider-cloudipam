package provider

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// These tests run the provider through Terraform against fakeIPAM, so they need no server.

// unitConfig is the hierarchy org → block → stage → subnetwork → secondary range with the first `levels` levels
// and a description on the one named by key.
func unitConfig(levels int, key, desc string) string {
	d := func(k string) string {
		if k == key {
			return `description = "` + desc + `"`
		}
		return ""
	}
	out := `
resource "cloudipam_org" "o" {
  name        = "acme"
  hyperscaler = "aws"
  ` + d("o") + `
}`
	if levels > 1 {
		out += `
resource "cloudipam_block" "b" {
  org_id = cloudipam_org.o.id
  name   = "main"
  cidr   = "10.0.0.0/8"
  ` + d("b") + `
}`
	}
	if levels > 2 {
		out += `
resource "cloudipam_stage" "s" {
  block_id      = cloudipam_block.b.id
  stage_type    = "prod"
  prefix_length = 16
  ` + d("s") + `
}`
	}
	if levels > 3 {
		out += `
resource "cloudipam_subnetwork" "n" {
  stage_id      = cloudipam_stage.s.id
  name          = "app"
  subnet_type   = "internal"
  prefix_length = 24
  ` + d("n") + `
}`
	}
	if levels > 4 {
		out += `
resource "cloudipam_secondary_range" "r" {
  subnetwork_id = cloudipam_subnetwork.n.id
  name          = "pods"
  kind          = "pods"
  cidr          = "100.64.0.0/20"
  ` + d("r") + `
}`
	}
	return out
}

var unitLevels = []struct{ key, addr, path string }{
	{"o", "cloudipam_org.o", "/v1/orgs/"}, {"b", "cloudipam_block.b", "/v1/blocks/"}, {"s", "cloudipam_stage.s", "/v1/stages/"},
	{"n", "cloudipam_subnetwork.n", "/v1/subnetworks/"}, {"r", "cloudipam_secondary_range.r", "/v1/secondary-ranges/"},
}

// Create, update (only the changed field, with If-Match), import and destroy for every spec.
func TestUnitResources(t *testing.T) {
	for i, l := range unitLevels {
		t.Run(l.addr, func(t *testing.T) {
			f := newFake(t)
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps: []resource.TestStep{
					{Config: unitConfig(i+1, l.key, "one"), Check: resource.TestCheckResourceAttr(l.addr, "description", "one")},
					{Config: unitConfig(i+1, l.key, "two"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(l.addr, plancheck.ResourceActionUpdate)}},
						Check: func(s *terraform.State) error {
							id := s.RootModule().Resources[l.addr].Primary.ID
							p := f.requests("PATCH", l.path+id)
							if len(p) != 1 || !reflect.DeepEqual(p[0].Body, map[string]any{"description": "two"}) || p[0].IfMatch != `"1"` {
								t.Errorf("PATCH = %+v, want one request with only description and If-Match \"1\"", p)
							}
							return nil
						}},
					{ResourceName: l.addr, ImportState: true, ImportStateVerify: true,
						ImportStateVerifyIgnore: []string{"prefix_length", "recursive_delete"}},
				},
			})
			if d := f.requests("DELETE", l.path); len(d) != 1 || d[0].IfMatch != `"2"` {
				t.Errorf("DELETE = %+v, want one request with If-Match \"2\"", d)
			}
		})
	}
}

// prefix_length is only sent on create, never on update, and never together with cidr.
func TestUnitPrefixLengthIsInput(t *testing.T) {
	f := newFake(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: unitConfig(4, "n", "one")},
			{Config: unitConfig(4, "n", "two")},
		},
	})
	c := f.requests("POST", "/v1/stages/")
	if len(c) != 1 || c[0].Body["prefix_length"] != float64(24) || c[0].Body["cidr"] != nil {
		t.Errorf("subnetwork create body = %+v, want prefix_length 24 and no cidr", c)
	}
	for _, r := range f.requests("PATCH", "/v1/") {
		if _, ok := r.Body["prefix_length"]; ok {
			t.Errorf("PATCH sent prefix_length: %+v", r)
		}
	}
}

// A 404 on read drops the resource from state, so the next plan re-creates it.
func TestUnitDeletedOutsideTerraform(t *testing.T) {
	f := newFake(t)
	var id string
	cfg := unitConfig(1, "o", "x")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: cfg, Check: func(s *terraform.State) error {
				id = s.RootModule().Resources["cloudipam_org.o"].Primary.ID
				return nil
			}},
			{PreConfig: func() { f.remove(id) }, Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("cloudipam_org.o", plancheck.ResourceActionCreate)}}},
		},
	})
}

type beforeApply func()

func (b beforeApply) CheckPlan(context.Context, plancheck.CheckPlanRequest, *plancheck.CheckPlanResponse) {
	b()
}

// A change between plan and apply gives a 412, which is shown with the refresh hint instead of overwriting it.
func TestUnitStale(t *testing.T) {
	f := newFake(t)
	var id string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: unitConfig(1, "o", "one"), Check: func(s *terraform.State) error {
				id = s.RootModule().Resources["cloudipam_org.o"].Primary.ID
				return nil
			}},
			{Config: unitConfig(1, "o", "two"), ExpectError: regexp.MustCompile(`(?s)changed outside Terraform, run a refresh`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{beforeApply(func() { f.touch(id) })}}},
			{RefreshState: true, ExpectNonEmptyPlan: true}, // the destroy at the end needs the current revision
		},
	})
}

// recursive_delete adds ?recursive=true; without it the DELETE has no query.
func TestUnitRecursiveDelete(t *testing.T) {
	for _, on := range []bool{false, true} {
		t.Run(map[bool]string{false: "off", true: "on"}[on], func(t *testing.T) {
			f := newFake(t)
			extra := ""
			if on {
				extra = "recursive_delete = true"
			}
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps: []resource.TestStep{{Config: `
resource "cloudipam_org" "o" {
  name        = "acme"
  hyperscaler = "aws"
  ` + extra + `
}`}},
			})
			d := f.requests("DELETE", "/v1/orgs/")
			if len(d) != 1 || strings.Contains(d[0].URI, "recursive=true") != on {
				t.Errorf("DELETE = %+v, want recursive=%v", d, on)
			}
		})
	}
}

// Removing description from the configuration sends an empty string; removing region sends null.
func TestUnitClearsOptional(t *testing.T) {
	f := newFake(t)
	cfg := func(extra string) string {
		return unitConfig(4, "", "")[:strings.LastIndex(unitConfig(4, "", ""), "}")] + extra + "\n}"
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: cfg("description = \"d\"\n  region = \"eu\""), Check: resource.TestCheckResourceAttr("cloudipam_subnetwork.n", "region", "eu")},
			{Config: cfg(""), Check: resource.TestCheckNoResourceAttr("cloudipam_subnetwork.n", "region")},
		},
	})
	p := f.requests("PATCH", "/v1/subnetworks/")
	if len(p) != 1 || !reflect.DeepEqual(p[0].Body, map[string]any{"description": "", "region": nil}) {
		t.Errorf("PATCH = %+v, want description \"\" and region null", p)
	}
}

func TestUnitDataSources(t *testing.T) {
	f := newFake(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{Config: `
data "cloudipam_next_available" "n" {
  block_id        = "b1"
  prefix_length   = 16
  candidate_count = 2
}
data "cloudipam_lookup" "found" { q = "10.0.0.7" }
data "cloudipam_lookup" "empty" { q = "nothing" }`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("data.cloudipam_next_available.n", "cidr", "10.0.0.0/16"),
				resource.TestCheckResourceAttr("data.cloudipam_next_available.n", "candidates.#", "2"),
				resource.TestCheckResourceAttr("data.cloudipam_lookup.found", "matches.#", "1"),
				resource.TestCheckResourceAttr("data.cloudipam_lookup.found", "matches.0.cidr", "10.0.0.0/24"),
				resource.TestCheckResourceAttr("data.cloudipam_lookup.found", "matches.0.kind", "subnetwork"),
				resource.TestCheckResourceAttr("data.cloudipam_lookup.empty", "matches.#", "0"),
			)}},
	})
	if r := f.requests("GET", "/v1/blocks/b1/next-available"); len(r) == 0 || !strings.Contains(r[0].URI, "prefix_length=16&count=2") {
		t.Errorf("next-available requests = %+v", r)
	}
}

// The catalog resources are identified by their slug, which is also the import ID.
func TestUnitCatalog(t *testing.T) {
	for _, c := range []struct{ addr, path, cfg string }{
		{"cloudipam_hyperscaler.h", "/v1/hyperscalers/", `
resource "cloudipam_hyperscaler" "h" {
  slug                    = "onprem"
  display_name            = "On premises"
  reserved_ips_per_subnet = 2
  description             = "DESC"
}`},
		{"cloudipam_stage_type.t", "/v1/stage-types/", `
resource "cloudipam_stage_type" "t" {
  slug         = "perf"
  display_name = "Performance"
  sort_order   = 35
  description  = "DESC"
}`},
		{"cloudipam_subnet_type.t", "/v1/subnet-types/", `
resource "cloudipam_subnet_type" "t" {
  slug         = "mgmt"
  display_name = "Management"
  description  = "DESC"
}`},
	} {
		t.Run(c.addr, func(t *testing.T) {
			f := newFake(t)
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps: []resource.TestStep{
					{Config: strings.Replace(c.cfg, "DESC", "one", 1), Check: resource.TestCheckResourceAttrSet(c.addr, "id")},
					{Config: strings.Replace(c.cfg, "DESC", "two", 1), Check: func(s *terraform.State) error {
						id := s.RootModule().Resources[c.addr].Primary.ID
						p := f.requests("PATCH", c.path+id)
						if len(p) != 1 || !reflect.DeepEqual(p[0].Body, map[string]any{"description": "two"}) || p[0].IfMatch != `"1"` {
							t.Errorf("PATCH = %+v, want only description with If-Match \"1\"", p)
						}
						return nil
					}},
					{ResourceName: c.addr, ImportState: true, ImportStateVerify: true},
				},
			})
			if d := f.requests("DELETE", c.path); len(d) != 1 || d[0].IfMatch != `"2"` {
				t.Errorf("DELETE = %+v, want one request with If-Match \"2\"", d)
			}
		})
	}
}

// Every object data source finds its resource by id and by name, and the lookups fail clearly.
func TestUnitObjectData(t *testing.T) {
	newFake(t)
	cfg := unitConfig(4, "", "") + `
resource "cloudipam_hyperscaler" "h" {
  slug         = "onprem"
  display_name = "On premises"
}
data "cloudipam_org" "by_name" { name = cloudipam_org.o.name }
data "cloudipam_block" "by_name" {
  org_id = cloudipam_org.o.id
  name   = cloudipam_block.b.name
}
data "cloudipam_stage" "by_name" {
  block_id = cloudipam_block.b.id
  name     = cloudipam_stage.s.name
}
data "cloudipam_subnetwork" "by_id" { id = cloudipam_subnetwork.n.id }
data "cloudipam_hyperscaler" "by_slug" { slug = cloudipam_hyperscaler.h.slug }`
	pair := func(data, res string, attrs ...string) []resource.TestCheckFunc {
		out := []resource.TestCheckFunc{resource.TestCheckResourceAttrPair("data.cloudipam_"+data, "id", "cloudipam_"+res, "id")}
		for _, a := range attrs {
			out = append(out, resource.TestCheckResourceAttrPair("data.cloudipam_"+data, a, "cloudipam_"+res, a))
		}
		return out
	}
	var checks []resource.TestCheckFunc
	for _, c := range [][]resource.TestCheckFunc{
		pair("org.by_name", "org.o", "hyperscaler", "revision"),
		pair("block.by_name", "block.b", "cidr", "org_id"),
		pair("stage.by_name", "stage.s", "cidr", "stage_type", "block_id"),
		pair("subnetwork.by_id", "subnetwork.n", "cidr", "name", "stage_id", "subnet_type"),
		pair("hyperscaler.by_slug", "hyperscaler.h", "display_name"),
	} {
		checks = append(checks, c...)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: cfg, Check: resource.ComposeTestCheckFunc(checks...)},
			{Config: `data "cloudipam_org" "x" { name = "nope" }`, ExpectError: regexp.MustCompile(`no org named "nope"`)},
			{Config: `data "cloudipam_org" "x" { id = "missing" }`, ExpectError: regexp.MustCompile(`No org with id`)},
			{Config: `data "cloudipam_org" "x" {}`, ExpectError: regexp.MustCompile(`Set id or name`)},
			{Config: `data "cloudipam_block" "x" { name = "main" }`, ExpectError: regexp.MustCompile(`parent id is required`)},
			{Config: `
resource "cloudipam_org" "a" {
  name        = "twin"
  hyperscaler = "aws"
}
resource "cloudipam_org" "b" {
  name        = "twin"
  hyperscaler = "aws"
}
data "cloudipam_org" "x" {
  name       = "twin"
  depends_on = [cloudipam_org.a, cloudipam_org.b]
}`, ExpectError: regexp.MustCompile(`2 org objects are named "twin"`)},
		},
	})
}

// A timeouts block is accepted and enforced: a slow server fails the create after the configured time.
func TestUnitTimeouts(t *testing.T) {
	f := newFake(t)
	cfg := func(create string) string {
		return `
resource "cloudipam_org" "o" {
  name        = "acme"
  hyperscaler = "aws"
  timeouts {
    create = "` + create + `"
    update = "5m"
    delete = "5m"
  }
}`
	}
	f.delay = 400 * time.Millisecond
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: cfg("100ms"), ExpectError: regexp.MustCompile(`(?s)Create failed.*deadline exceeded`)},
			{PreConfig: func() { f.delay = 0 }, Config: cfg("1m"), Check: resource.TestCheckResourceAttr("cloudipam_org.o", "timeouts.create", "1m")},
			{Config: cfg("1m") + "\n", PlanOnly: true}, // the block does not cause a diff
		},
	})
}

// namePath builds org/block/... from the names in state, as a user would type them.
func namePath(levels int) func(*terraform.State) (string, error) {
	return func(s *terraform.State) (string, error) {
		var names []string
		for _, a := range []string{"cloudipam_org.o", "cloudipam_block.b", "cloudipam_stage.s", "cloudipam_subnetwork.n", "cloudipam_secondary_range.r"}[:levels] {
			names = append(names, s.RootModule().Resources[a].Primary.Attributes["name"])
		}
		return strings.Join(names, "/"), nil
	}
}

// Import by name path works for every hierarchy resource and agrees with the id.
func TestUnitImportByPath(t *testing.T) {
	for i, l := range unitLevels {
		t.Run(l.addr, func(t *testing.T) {
			newFake(t)
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps: []resource.TestStep{
					{Config: unitConfig(i+1, "", "")},
					{ResourceName: l.addr, ImportState: true, ImportStateVerify: true, ImportStateIdFunc: namePath(i + 1),
						ImportStateVerifyIgnore: []string{"prefix_length", "recursive_delete"}},
				},
			})
		})
	}
}

func TestUnitImportByPathErrors(t *testing.T) {
	newFake(t)
	for name, c := range map[string]struct{ id, err string }{
		"too few names": {"acme/main", `a stage is imported as "org-name/block-name/stage-name"`},
		"unknown name":  {"acme/nope/x", `no block named "nope"`},
	} {
		t.Run(name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps: []resource.TestStep{
					{Config: unitConfig(3, "", "")},
					{ResourceName: "cloudipam_stage.s", ImportState: true, ImportStateId: c.id, ExpectError: regexp.MustCompile(c.err)},
				},
			})
		})
	}
}

// Import blocks with an id or with a resource identity (Terraform 1.12 and newer).
func TestUnitImportIdentity(t *testing.T) {
	for _, kind := range []resource.ImportStateKind{resource.ImportBlockWithID, resource.ImportBlockWithResourceIdentity} {
		for i, l := range unitLevels {
			t.Run(fmt.Sprintf("%d/%s", kind, l.addr), func(t *testing.T) {
				newFake(t)
				resource.UnitTest(t, resource.TestCase{
					ProtoV6ProviderFactories: factories,
					TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)},
					Steps: []resource.TestStep{
						{Config: cidrConfig(i + 1)},
						{ResourceName: l.addr, ImportState: true, ImportStateKind: kind},
					},
				})
			})
		}
	}
}

// cidrConfig is unitConfig with explicit cidrs, so an import block plans no change (prefix_length is not stored by the
// server and shows up as a state-only update after an import).
func cidrConfig(levels int) string {
	return strings.NewReplacer("prefix_length = 16", `cidr = "10.1.0.0/16"`, "prefix_length = 24", `cidr = "10.1.0.0/24"`).Replace(unitConfig(levels, "", ""))
}
