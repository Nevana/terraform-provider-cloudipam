package provider

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

var factories = map[string]func() (tfprotov6.ProviderServer, error){
	"cloudipam": providerserver.NewProtocol6WithError(New("test")()),
}

// testOrgName returns an org name unique to this test, so an aborted run cannot block the next one.
// The sweeper (`make sweep`) deletes leftovers that start with testOrgPrefix.
func testOrgName(kind string) string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return testOrgPrefix + kind + "-" + hex.EncodeToString(b[:])
}

// Acceptance tests run against a live cloud-ipam:
// TF_ACC=1 CLOUD_IPAM_URL=… CLOUD_IPAM_TOKEN=… go test ./...
func acc(t *testing.T) {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC=1 to run against a cloud-ipam server")
	}
}

// chain is the hierarchy org → block → stage → subnetwork → secondary range, each level with its own description,
// so a test can change one resource. org is the org name, which must be unique per test; levels is how many
// levels to include (1 = org only).
func chain(org string, levels int, desc map[string]string) string {
	d := func(k string) string { return `description = "` + desc[k] + `"` }
	out := `
resource "cloudipam_org" "o" {
  name        = "` + org + `"
  hyperscaler = "aws"
  ` + d("o") + `
}`
	if levels > 1 {
		out += `
resource "cloudipam_block" "b" {
  org_id              = cloudipam_org.o.id
  name                = "main"
  cidr                = "10.0.0.0/8"
  deletion_protection = false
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

// TestAccResources creates, updates (description, in place), imports and destroys each resource with its parents.
func TestAccResources(t *testing.T) {
	acc(t)
	for i, c := range []struct{ key, addr string }{
		{"o", "cloudipam_org.o"}, {"b", "cloudipam_block.b"}, {"s", "cloudipam_stage.s"},
		{"n", "cloudipam_subnetwork.n"}, {"r", "cloudipam_secondary_range.r"},
	} {
		t.Run(c.addr, func(t *testing.T) {
			org := testOrgName("res-" + c.key)
			cfg := func(desc string) string { return chain(org, i+1, map[string]string{c.key: desc}) }
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps: []resource.TestStep{
					{Config: cfg("one"), Check: resource.ComposeTestCheckFunc(
						resource.TestCheckResourceAttr(c.addr, "description", "one"),
						resource.TestCheckResourceAttrSet(c.addr, "id"),
					)},
					{Config: cfg("two"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(c.addr, plancheck.ResourceActionUpdate)}},
						Check: resource.TestCheckResourceAttr(c.addr, "description", "two")},
					{ResourceName: c.addr, ImportState: true, ImportStateVerify: true,
						ImportStateVerifyIgnore: []string{"prefix_length", "recursive_delete"}},
				},
			})
		})
	}
}

// Stage and subnetwork allocations: the server picks the CIDR from prefix_length.
func TestAccAllocation(t *testing.T) {
	acc(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{Config: chain(testOrgName("alloc"), 4, nil), Check: resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttr("cloudipam_stage.s", "cidr", "10.0.0.0/16"),
			resource.TestCheckResourceAttr("cloudipam_subnetwork.n", "cidr", "10.0.0.0/24"),
		)}},
	})
}

// A subnetwork that switches from prefix_length to the equal cidr stays; a different prefix_length replaces it.
func TestAccPrefixLengthVsCIDR(t *testing.T) {
	acc(t)
	org := testOrgName("prefix")
	cfg := func(alloc string) string {
		return `
resource "cloudipam_org" "o" {
  name        = "` + org + `"
  hyperscaler = "aws"
}
resource "cloudipam_block" "b" {
  org_id              = cloudipam_org.o.id
  name                = "main"
  cidr                = "10.0.0.0/8"
  deletion_protection = false
}
resource "cloudipam_stage" "s" {
  block_id   = cloudipam_block.b.id
  stage_type = "prod"
  cidr       = "10.0.0.0/16"
}
resource "cloudipam_subnetwork" "n" {
  stage_id    = cloudipam_stage.s.id
  name        = "app"
  subnet_type = "internal"
  ` + alloc + `
}`
	}
	action := func(a plancheck.ResourceActionType) resource.ConfigPlanChecks {
		return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("cloudipam_subnetwork.n", a)}}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: cfg("prefix_length = 24")},
			{Config: cfg(`cidr = "10.0.0.0/24"`), ConfigPlanChecks: action(plancheck.ResourceActionUpdate)},
			{Config: cfg("prefix_length = 24"), ConfigPlanChecks: action(plancheck.ResourceActionUpdate)},
			{Config: cfg("prefix_length = 25"), ConfigPlanChecks: action(plancheck.ResourceActionDestroyBeforeCreate)},
		},
	})
}

// A block's cidr changes in place: its children stay, and a shrink that would orphan one is refused by the server.
func TestAccBlockCIDRInPlace(t *testing.T) {
	acc(t)
	org := testOrgName("grow")
	cfg := func(cidr string) string {
		return `
resource "cloudipam_org" "o" {
  name        = "` + org + `"
  hyperscaler = "aws"
}
resource "cloudipam_block" "b" {
  org_id              = cloudipam_org.o.id
  name                = "main"
  cidr                = "` + cidr + `"
  deletion_protection = false
}
resource "cloudipam_stage" "s" {
  block_id   = cloudipam_block.b.id
  stage_type = "prod"
  cidr       = "10.0.0.0/16"
}`
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: cfg("10.0.0.0/8")},
			{Config: cfg("10.0.0.0/7"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("cloudipam_block.b", plancheck.ResourceActionUpdate),
				plancheck.ExpectResourceAction("cloudipam_stage.s", plancheck.ResourceActionNoop),
			}}, Check: resource.TestCheckResourceAttr("cloudipam_block.b", "cidr", "10.0.0.0/7")},
			{Config: cfg("10.0.0.0/24"), ExpectError: regexp.MustCompile(`(?s)CIDR_WOULD_ORPHAN_CHILDREN`)},
		},
	})
}

// outOfBand talks to the server like a second user would.
func outOfBand() *client {
	return newClient(os.Getenv("CLOUD_IPAM_URL"), os.Getenv("CLOUD_IPAM_TOKEN"), "acc-test", nil)
}

// revision reads the current revision of a subnetwork, which If-Match needs.
func revision(t *testing.T, id string) int64 {
	t.Helper()
	obj, err := outOfBand().do(context.Background(), "GET", "/v1/subnetworks/"+id, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	return int64(obj["revision"].(float64))
}

func subnetworkID(s *terraform.State) string {
	return s.RootModule().Resources["cloudipam_subnetwork.n"].Primary.ID
}

// TestAccDrift deletes the subnetwork behind Terraform's back: the next plan re-creates it.
func TestAccDrift(t *testing.T) {
	acc(t)
	var id string
	cfg := chain(testOrgName("drift"), 4, nil)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: cfg, Check: func(s *terraform.State) error { id = subnetworkID(s); return nil }},
			{PreConfig: func() {
				if _, err := outOfBand().do(context.Background(), "DELETE", "/v1/subnetworks/"+id, nil, revision(t, id)); err != nil {
					t.Fatal(err)
				}
			}, Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("cloudipam_subnetwork.n", plancheck.ResourceActionCreate)}}},
		},
	})
}

// changeBeforeApply edits a resource on the server after the plan was made, as a second user would.
type changeBeforeApply struct{ do func() }

func (c changeBeforeApply) CheckPlan(context.Context, plancheck.CheckPlanRequest, *plancheck.CheckPlanResponse) {
	c.do()
}

// TestAccRevisionConflict: the object changes between plan and apply, so If-Match fails with a 412 diagnostic
// instead of overwriting the other change.
func TestAccRevisionConflict(t *testing.T) {
	acc(t)
	var id string
	org := testOrgName("412")
	cfg := func(desc string) string { return chain(org, 4, map[string]string{"n": desc}) }
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: cfg("one"), Check: func(s *terraform.State) error { id = subnetworkID(s); return nil }},
			{Config: cfg("two"), ExpectError: regexp.MustCompile(`(?s)changed outside OpenTofu/Terraform`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{changeBeforeApply{func() {
					_, err := outOfBand().do(context.Background(), "PATCH", "/v1/subnetworks/"+id,
						map[string]any{"description": "by someone else"}, revision(t, id))
					if err != nil {
						t.Fatal(err)
					}
				}}}}},
			{RefreshState: true, ExpectNonEmptyPlan: true}, // so the final destroy sends the current revision
		},
	})
}
