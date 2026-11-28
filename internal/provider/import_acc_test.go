package provider

import (
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// Import by name path through the real list endpoints; the result equals import by id.
func TestAccImportByPath(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC=1 to run against a cloud-ipam server")
	}
	cfg := `
resource "cloudipam_org" "o" {
  name        = "tfacc-path"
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
  name       = "prod"
  stage_type = "prod"
  cidr       = "10.0.0.0/16"
}
resource "cloudipam_subnetwork" "n" {
  stage_id    = cloudipam_stage.s.id
  name        = "app"
  subnet_type = "internal"
  cidr        = "10.0.0.0/24"
}
resource "cloudipam_secondary_range" "r" {
  subnetwork_id = cloudipam_subnetwork.n.id
  name          = "pods"
  kind          = "pods"
  cidr          = "100.64.0.0/20"
}`
	path := func(levels int) resource.ImportStateIdFunc {
		return func(*terraform.State) (string, error) {
			return strings.Join([]string{"tfacc-path", "main", "prod", "app", "pods"}[:levels], "/"), nil
		}
	}
	steps := []resource.TestStep{{Config: cfg}}
	for i, a := range []string{"cloudipam_org.o", "cloudipam_block.b", "cloudipam_stage.s", "cloudipam_subnetwork.n", "cloudipam_secondary_range.r"} {
		steps = append(steps, resource.TestStep{ResourceName: a, ImportState: true, ImportStateIdFunc: path(i + 1),
			ImportStateVerify: true, ImportStateVerifyIgnore: []string{"recursive_delete"}})
	}
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: steps})
}
