package provider

import (
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// Removing description, labels and region from the configuration clears them on the server (and a resource
// created without them has an empty plan, which resource.Test checks after every step).
func TestAccClearOptionalAttributes(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC=1 to run against a cloud-ipam server")
	}
	cfg := func(extra string) string {
		return `
resource "cloudipam_org" "o" {
  name        = "tfacc-clear"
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
  cidr        = "10.0.0.0/24"
  ` + extra + `
}`
	}
	const n = "cloudipam_subnetwork.n"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: cfg(""), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(n, "description", ""),
				resource.TestCheckResourceAttr(n, "labels.%", "0"),
				resource.TestCheckNoResourceAttr(n, "region"),
			)},
			{Config: cfg(`description = "d"
  labels      = { team = "a" }
  region      = "eu-central-1"`), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(n, "description", "d"),
				resource.TestCheckResourceAttr(n, "labels.team", "a"),
				resource.TestCheckResourceAttr(n, "region", "eu-central-1"),
			)},
			{Config: cfg(""), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(n, "description", ""),
				resource.TestCheckResourceAttr(n, "labels.%", "0"),
				resource.TestCheckNoResourceAttr(n, "region"),
			)},
		},
	})
}
