package provider

import (
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// The catalog resources can be created in the same configuration that uses them, and updated and imported.
func TestAccCatalog(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC=1 to run against a cloud-ipam server")
	}
	cfg := func(desc string) string {
		return `
resource "cloudipam_hyperscaler" "h" {
  slug                    = "tfacc-cloud"
  display_name            = "Acceptance cloud"
  reserved_ips_per_subnet = 3
  description             = "` + desc + `"
}
resource "cloudipam_stage_type" "t" {
  slug         = "tfacc-stage"
  display_name = "Acceptance stage"
  sort_order   = 900
  description  = "` + desc + `"
}
resource "cloudipam_subnet_type" "t" {
  slug         = "tfacc-subnet"
  display_name = "Acceptance subnet"
  description  = "` + desc + `"
}
resource "cloudipam_org" "o" {
  name        = "tfacc-catalog"
  hyperscaler = cloudipam_hyperscaler.h.slug
}
resource "cloudipam_block" "b" {
  org_id              = cloudipam_org.o.id
  name                = "main"
  cidr                = "10.0.0.0/8"
  deletion_protection = false
}
resource "cloudipam_stage" "s" {
  block_id      = cloudipam_block.b.id
  stage_type    = cloudipam_stage_type.t.slug
  prefix_length = 16
}
resource "cloudipam_subnetwork" "n" {
  stage_id      = cloudipam_stage.s.id
  name          = "app"
  subnet_type   = cloudipam_subnet_type.t.slug
  prefix_length = 24
}`
	}
	imp := func(addr string) resource.TestStep {
		return resource.TestStep{ResourceName: addr, ImportState: true, ImportStateVerify: true}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: cfg("one"), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("cloudipam_hyperscaler.h", "id", "tfacc-cloud"),
				resource.TestCheckResourceAttr("cloudipam_hyperscaler.h", "enabled", "true"),
				resource.TestCheckResourceAttr("cloudipam_stage_type.t", "sort_order", "900"),
				resource.TestCheckResourceAttr("cloudipam_subnetwork.n", "cidr", "10.0.0.0/24"),
			)},
			{Config: cfg("two"), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("cloudipam_hyperscaler.h", "description", "two"),
				resource.TestCheckResourceAttr("cloudipam_stage_type.t", "description", "two"),
				resource.TestCheckResourceAttr("cloudipam_subnet_type.t", "description", "two"),
			)},
			imp("cloudipam_hyperscaler.h"), imp("cloudipam_stage_type.t"), imp("cloudipam_subnet_type.t"),
		},
	})
}
