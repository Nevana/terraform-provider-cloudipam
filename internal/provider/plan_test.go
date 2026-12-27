package provider

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// Other spellings of a range are refused while planning, or before the request when the value was not known.
func TestUnitCIDRSpelling(t *testing.T) {
	f := newFake(t)
	org := unitConfig(1, "", "")
	block := func(cidr string) string {
		return org + `
resource "terraform_data" "c" { input = "FD00::/48" }
resource "cloudipam_block" "b" {
  org_id = cloudipam_org.o.id
  name   = "six"
  cidr   = ` + cidr + `
}`
	}
	var steps []resource.TestStep
	for _, c := range []string{"FD00:10::/48", "fd00:0010::/48", "fd00:10:0:0:0:0:0:0/48"} {
		steps = append(steps, resource.TestStep{Config: block(`"` + c + `"`), ExpectError: regexp.MustCompile(`use\s+fd00:10::/48`)})
	}
	steps = append(steps, resource.TestStep{Config: block("terraform_data.c.output"), ExpectError: regexp.MustCompile(`(?s)canonical form.*fd00::/48`)},
		resource.TestStep{Config: block(`"fd00:10::/48"`)})
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: steps})
	if p := f.requests("POST", "/v1/orgs/"); len(p) != 1 {
		t.Errorf("only the canonical range may reach the server, got %+v", p)
	}
}

// A prefix_length that is only known after the apply is planned as a replacement, and one run is enough.
func TestUnitUnknownPrefixLength(t *testing.T) {
	newFake(t)
	cfg := func(n string) string {
		return unitConfig(3, "", "") + `
resource "terraform_data" "size" { input = ` + n + ` }
resource "cloudipam_subnetwork" "n" {
  stage_id      = cloudipam_stage.s.id
  name          = "app"
  subnet_type   = "internal"
  prefix_length = terraform_data.size.output
}`
	}
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{
		{Config: cfg("24")},
		{Config: cfg("24"), PlanOnly: true},
		{Config: cfg("25"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction("cloudipam_subnetwork.n", plancheck.ResourceActionReplace)}},
			Check: resource.TestCheckResourceAttr("cloudipam_subnetwork.n", "prefix_length", "25")},
	}})
}

// Malformed ids fail before any request is sent.
func TestUnitMalformedIDs(t *testing.T) {
	newFake(t)
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{
		{Config: `
resource "cloudipam_subnetwork" "n" {
  stage_id    = "../orgs?x="
  name        = "app"
  subnet_type = "internal"
  cidr        = "10.0.0.0/24"
}`, ExpectError: regexp.MustCompile(`is not an id`)},
		{Config: cidrConfig(5) + `
resource "cloudipam_hyperscaler" "h" {
  slug         = "onprem"
  display_name = "x"
}`},
		{ResourceName: "cloudipam_hyperscaler.h", ImportState: true, ImportStateId: "onprem?x=/y", ExpectError: regexp.MustCompile(`is not a lower-case slug`)},
		{ResourceName: "cloudipam_block.b", ImportState: true, ImportStateId: "nonsense", ExpectError: regexp.MustCompile(`neither an id`)},
	}})
}
