package provider

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestUnitIAMRoleAndGroup(t *testing.T) {
	f := newFake(t)
	cfg := func(title, perms, members string) string {
		return `
resource "cloudipam_role" "r" {
  name        = "reader"
  title       = "` + title + `"
  permissions = [` + perms + `]
}
resource "cloudipam_group" "g" {
  name    = "team"
  members = [` + members + `]
}`
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: cfg("one", `"ipam.orgs.get"`, `"u1"`), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("cloudipam_role.r", "id", "roles/custom.reader"),
				resource.TestCheckResourceAttr("cloudipam_group.g", "members.#", "1"), // the synced member is not shown
			)},
			{Config: cfg("two", `"ipam.orgs.get", "ipam.blocks.get"`, `"u1", "u2"`), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("cloudipam_role.r", plancheck.ResourceActionUpdate),
				plancheck.ExpectResourceAction("cloudipam_group.g", plancheck.ResourceActionUpdate)}},
				Check: resource.TestCheckResourceAttr("cloudipam_group.g", "members.#", "2")},
			{ResourceName: "cloudipam_role.r", ImportState: true, ImportStateId: "custom.reader", ImportStateVerify: true},
			{ResourceName: "cloudipam_group.g", ImportState: true, ImportStateVerify: true},
		},
	})
	if p := f.requests("PATCH", "/v1/iam/roles/custom.reader"); len(p) != 1 || !reflect.DeepEqual(p[0].Body["permissions"], []any{"ipam.blocks.get", "ipam.orgs.get"}) {
		t.Errorf("role PATCH = %+v", p)
	}
}

func TestUnitIAMServiceAccountAndToken(t *testing.T) {
	f := newFake(t)
	cfg := func(disabled string) string {
		return `
resource "cloudipam_service_account" "sa" {
  name     = "sa-ci"
  disabled = ` + disabled + `
}
resource "cloudipam_service_account_token" "t" {
  service_account_id = cloudipam_service_account.sa.id
  name               = "ci"
  expires_in_days    = 30
}`
	}
	var tokenID string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: cfg("false"), Check: resource.ComposeTestCheckFunc(
				resource.TestMatchResourceAttr("cloudipam_service_account_token.t", "token", regexp.MustCompile(`^ipam_t_secret`)),
				func(s *terraform.State) error {
					tokenID = s.RootModule().Resources["cloudipam_service_account_token.t"].Primary.ID
					return nil
				})},
			{Config: cfg("true"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("cloudipam_service_account.sa", plancheck.ResourceActionUpdate),
				plancheck.ExpectResourceAction("cloudipam_service_account_token.t", plancheck.ResourceActionNoop)}}},
			{ResourceName: "cloudipam_service_account.sa", ImportState: true, ImportStateVerify: true},
			// the secret is not recoverable, so an import leaves it empty
			{ResourceName: "cloudipam_service_account_token.t", ImportState: true, ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return s.RootModule().Resources["cloudipam_service_account.sa"].Primary.ID + "/" + tokenID, nil
				}, ImportStateVerifyIgnore: []string{"token", "expires_in_days"}},
			// a token revoked behind Terraform's back is created again
			{PreConfig: func() { f.remove("token:" + tokenID) }, Config: cfg("true"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("cloudipam_service_account_token.t", plancheck.ResourceActionCreate)}}},
		},
	})
	patch := f.requests("PATCH", "/v1/iam/service-accounts/")
	if len(patch) != 1 || patch[0].IfMatch != `"1"` || !reflect.DeepEqual(patch[0].Body, map[string]any{"disabled": true}) {
		t.Errorf("service account PATCH = %+v, want disabled with If-Match \"1\"", patch)
	}
}

// The secret never appears in plan output: the attribute is sensitive.
func TestTokenSecretIsSensitive(t *testing.T) {
	var resp fwresource.SchemaResponse
	(&tokenResource{}).Schema(context.Background(), fwresource.SchemaRequest{}, &resp)
	if !resp.Schema.Attributes["token"].IsSensitive() {
		t.Fatal("token must be sensitive")
	}
}

func TestUnitIdentityProviderAndSettings(t *testing.T) {
	f := newFake(t)
	cfg := func(name string, days int) string {
		return `
resource "cloudipam_identity_provider" "g" {
  id                = "google"
  kind              = "google"
  display_name      = "` + name + `"
  client_id         = "1234.apps.googleusercontent.com"
  client_secret_env = "IPAM_OIDC_GOOGLE_SECRET"
  allowed_domains   = ["acme.com"]
}
resource "cloudipam_settings" "s" {
  audit_retention_days = ` + fmt.Sprint(days) + `
}`
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: cfg("Google", 30), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("cloudipam_identity_provider.g", "enabled", "true"),
				resource.TestCheckResourceAttr("cloudipam_identity_provider.g", "redirect_uri", "https://ipam.test/auth/google"),
				resource.TestCheckResourceAttr("cloudipam_settings.s", "audit_retention_days", "30"),
				resource.TestCheckResourceAttr("cloudipam_settings.s", "protect_new_blocks", "true"), // left out: the server's value
			)},
			{Config: cfg("Google Workspace", 60), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("cloudipam_identity_provider.g", "display_name", "Google Workspace"),
				resource.TestCheckResourceAttr("cloudipam_settings.s", "audit_retention_days", "60"),
			)},
			{ResourceName: "cloudipam_identity_provider.g", ImportState: true, ImportStateId: "google", ImportStateVerify: true},
			{ResourceName: "cloudipam_settings.s", ImportState: true, ImportStateId: "settings", ImportStateVerify: true},
		},
	})
	if p := f.requests("PATCH", "/v1/iam/identity-providers/google"); len(p) != 1 || p[0].IfMatch != `"1"` {
		t.Errorf("identity provider PATCH = %+v", p)
	}
}
