package provider

import (
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// Roles, groups, service accounts and tokens against a real cloud-ipam (the token must belong to a super admin).
var regexpToken = regexp.MustCompile(`^ipam_t_`)

func TestAccIAM(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC=1 to run against a cloud-ipam server")
	}
	cfg := func(title string, disabled bool) string {
		return `
resource "cloudipam_role" "r" {
  name        = "tfacc-reader"
  title       = "` + title + `"
  permissions = ["ipam.orgs.get", "ipam.blocks.get"]
}
resource "cloudipam_group" "g" {
  name         = "tfacc-team"
  display_name = "` + title + `"
}
resource "cloudipam_service_account" "sa" {
  name     = "sa-tfacc"
  disabled = ` + map[bool]string{false: "false", true: "true"}[disabled] + `
}
resource "cloudipam_service_account_token" "t" {
  service_account_id = cloudipam_service_account.sa.id
  name               = "ci"
  expires_in_days    = 30
}`
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: cfg("one", false), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("cloudipam_role.r", "id", "roles/custom.tfacc-reader"),
				resource.TestCheckResourceAttr("cloudipam_role.r", "permissions.#", "2"),
				resource.TestCheckResourceAttr("cloudipam_group.g", "members.#", "0"),
				resource.TestCheckResourceAttr("cloudipam_service_account.sa", "disabled", "false"),
				resource.TestMatchResourceAttr("cloudipam_service_account_token.t", "token", regexpToken),
			)},
			{Config: cfg("two", false), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("cloudipam_role.r", "title", "two"),
				resource.TestCheckResourceAttr("cloudipam_group.g", "display_name", "two"),
			)},
			{ResourceName: "cloudipam_role.r", ImportState: true, ImportStateId: "tfacc-reader", ImportStateVerify: true},
			{ResourceName: "cloudipam_group.g", ImportState: true, ImportStateVerify: true},
			{ResourceName: "cloudipam_service_account.sa", ImportState: true, ImportStateVerify: true},
			// disabling revokes the token on the server: the next refresh drops it and the plan creates a new one
			{Config: cfg("two", true), ExpectNonEmptyPlan: true},
		},
	})
}
