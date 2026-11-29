package provider

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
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

// Runs against a live cloud-ipam: TF_ACC=1 CLOUD_IPAM_URL=… CLOUD_IPAM_TOKEN=… go test ./...
func TestAccHierarchy(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC=1 to run against a cloud-ipam server")
	}
	org := testOrgName("hierarchy")
	cfg := func(desc string) string {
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
  block_id      = cloudipam_block.b.id
  stage_type    = "prod"
  prefix_length = 16
}
resource "cloudipam_subnetwork" "n" {
  stage_id      = cloudipam_stage.s.id
  name          = "app"
  subnet_type   = "internal"
  prefix_length = 24
  description   = "` + desc + `"
}
resource "cloudipam_secondary_range" "r" {
  subnetwork_id = cloudipam_subnetwork.n.id
  name          = "pods"
  kind          = "pods"
  cidr          = "100.64.0.0/20"
}`
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: cfg("one"), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("cloudipam_stage.s", "cidr", "10.0.0.0/16"),
				resource.TestCheckResourceAttr("cloudipam_subnetwork.n", "cidr", "10.0.0.0/24"),
			)},
			{Config: cfg("two"), Check: resource.TestCheckResourceAttr("cloudipam_subnetwork.n", "description", "two")},
			{ResourceName: "cloudipam_subnetwork.n", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"prefix_length"}},
			{ResourceName: "cloudipam_secondary_range.r", ImportState: true, ImportStateVerify: true},
		},
	})
}

// A subnetwork that switches from prefix_length to the equal cidr stays; a different prefix_length replaces it.
func TestAccPrefixLengthVsCIDR(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC=1 to run against a cloud-ipam server")
	}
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
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC=1 to run against a cloud-ipam server")
	}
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
