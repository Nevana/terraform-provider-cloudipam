package provider

import (
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// The object data sources find existing objects by name through the real list endpoints.
func TestAccObjectData(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC=1 to run against a cloud-ipam server")
	}
	cfg := `
resource "cloudipam_org" "o" {
  name        = "tfacc-data"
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
}
data "cloudipam_org" "o" { name = cloudipam_org.o.name }
data "cloudipam_block" "b" {
  org_id = data.cloudipam_org.o.id
  name   = cloudipam_block.b.name
}
data "cloudipam_stage" "s" {
  block_id = data.cloudipam_block.b.id
  name     = cloudipam_stage.s.name
}
data "cloudipam_subnetwork" "n" {
  stage_id = data.cloudipam_stage.s.id
  name     = cloudipam_subnetwork.n.name
}
data "cloudipam_stage_type" "prod" { slug = "prod" }`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{Config: cfg, Check: resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttrPair("data.cloudipam_org.o", "id", "cloudipam_org.o", "id"),
			resource.TestCheckResourceAttrPair("data.cloudipam_block.b", "id", "cloudipam_block.b", "id"),
			resource.TestCheckResourceAttrPair("data.cloudipam_stage.s", "cidr", "cloudipam_stage.s", "cidr"),
			resource.TestCheckResourceAttrPair("data.cloudipam_subnetwork.n", "cidr", "cloudipam_subnetwork.n", "cidr"),
			resource.TestCheckResourceAttr("data.cloudipam_stage_type.prod", "id", "prod"),
		)}},
	})
}
