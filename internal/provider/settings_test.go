package provider

import (
	"reflect"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const settingsAddr = "cloudipam_settings.s"

func settingsConfig(body string) string {
	return "resource \"cloudipam_settings\" \"s\" {\n" + body + "\n}"
}

// An empty string clears an optional setting; the layout ignores JSON formatting.
func TestUnitSettingsClearAndLayout(t *testing.T) {
	f := newFake(t)
	layout := `jsonencode([{ panel = "Alerts", x = 0, y = 0, w = 12, h = 4 }])`
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{
		{Config: settingsConfig(`alertmanager_url = "http://am:9093"` + "\n dashboard_default_layout = " + layout),
			Check: resource.TestCheckResourceAttr(settingsAddr, "alertmanager_url", "http://am:9093")},
		// Another way to write the same layout stays as it is written.
		{Config: settingsConfig(`dashboard_default_layout = "[ {\"y\":0,\"x\":0,\"w\":12,\"panel\":\"Alerts\",\"h\":4} ]"`),
			Check: resource.TestMatchResourceAttr(settingsAddr, "dashboard_default_layout", regexp.MustCompile(`^\[ \{"y"`))},
		{ResourceName: settingsAddr, ImportState: true, ImportStateId: "settings", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"dashboard_default_layout"}},
		{Config: settingsConfig("alertmanager_url = \"\"\n dashboard_default_layout = \"\""),
			Check: resource.TestCheckResourceAttr(settingsAddr, "alertmanager_url", "")},
		{Config: settingsConfig(""), PlanOnly: true},
		{Config: settingsConfig(`elastic_index = ""`), ExpectError: regexp.MustCompile(`must not be empty`)},
		{Config: settingsConfig(`dashboard_default_layout = "{}"`), ExpectError: regexp.MustCompile(`must be a JSON list`)},
		{Config: settingsConfig("")},
	}})
	p := f.requests("PATCH", "/v1/settings")
	if len(p) != 3 || p[2].Body["alertmanager_url"] != nil || p[2].Body["dashboard_default_layout"] != nil {
		t.Fatalf("PATCH = %+v, want the third one to send null", p)
	}
	if want := []any{map[string]any{"panel": "Alerts", "x": 0.0, "y": 0.0, "w": 12.0, "h": 4.0}}; !reflect.DeepEqual(p[0].Body["dashboard_default_layout"], want) {
		t.Errorf("layout = %v", p[0].Body["dashboard_default_layout"])
	}
}

// Settings the server does not know are null, and setting one says so. A token that sees only some is refused.
func TestUnitSettingsUnknownAndHidden(t *testing.T) {
	f := newFake(t)
	var all map[string]any
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{
		{Config: settingsConfig("audit_retention_days = 365"), Check: resource.ComposeTestCheckFunc(
			resource.TestCheckNoResourceAttr(settingsAddr, "invite_valid_hours"),
			resource.TestCheckNoResourceAttr(settingsAddr, "require_mfa_local_admins"))},
		{Config: settingsConfig("audit_retention_days = 365\ninvite_valid_hours = 48"), ExpectError: regexp.MustCompile(`does not know\s+invite_valid_hours`)},
		{PreConfig: func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			all = f.objs["settings"]
			f.objs["settings"] = map[string]any{"revision": 9.0, "protect_new_blocks": true}
		}, Config: settingsConfig("audit_retention_days = 365"), ExpectError: regexp.MustCompile(`needs the\s+token\s+of\s+a\s+super\s+admin`)},
		{PreConfig: func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.objs["settings"] = all
		}, Config: settingsConfig("audit_retention_days = 365"), PlanOnly: true},
	}})
}

func TestAccSettingsClear(t *testing.T) {
	acc(t)
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{
		{Config: settingsConfig(`alertmanager_url = "http://am.example.com:9093"
splunk_index = "audit"
dashboard_default_layout = jsonencode([{ panel = "Alerts", x = 0, y = 0, w = 12, h = 4 }])`),
			Check: resource.TestCheckResourceAttr(settingsAddr, "splunk_index", "audit")},
		{ResourceName: settingsAddr, ImportState: true, ImportStateId: "settings", ImportStateVerify: true},
		{Config: settingsConfig(`alertmanager_url = ""
splunk_index = ""
dashboard_default_layout = ""`), Check: resource.TestCheckResourceAttr(settingsAddr, "splunk_index", "")},
	}})
}

// What a kind needs is checked while planning, and domains must be written as the server stores them.
func TestUnitIdentityProviderKinds(t *testing.T) {
	newFake(t)
	cfg := func(kind, extra string) string {
		return `
resource "cloudipam_identity_provider" "p" {
  id                = "` + kind + `"
  kind              = "` + kind + `"
  display_name      = "x"
  client_id         = "x"
  client_secret_env = "IPAM_OIDC_X"
  ` + extra + `
}`
	}
	issuer := `issuer = "https://id.example.com/a"`
	var steps []resource.TestStep
	for _, k := range []string{"okta", "auth0", "keycloak", "oidc"} {
		steps = append(steps, resource.TestStep{Config: cfg(k, ""), ExpectError: regexp.MustCompile(`issuer is required`)}, resource.TestStep{Config: cfg(k, issuer)})
	}
	steps = append(steps,
		resource.TestStep{Config: cfg("gitlab", "")},
		resource.TestStep{Config: cfg("entra", ""), ExpectError: regexp.MustCompile(`tenant_id is required`)},
		resource.TestStep{Config: cfg("github", ""), ExpectError: regexp.MustCompile(`is not google, entra`)},
		resource.TestStep{Config: cfg("google", `allowed_domains = ["Example.com"]`), ExpectError: regexp.MustCompile(`not a lower-case\s+domain`)},
		resource.TestStep{Config: `
resource "terraform_data" "d" { input = "Example.com" }` + cfg("google", `allowed_domains = [terraform_data.d.output]`), ExpectError: regexp.MustCompile(`not a lower-case\s+domain`)})
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: steps})
}

func TestAccIdentityProviderKeycloak(t *testing.T) {
	acc(t)
	cfg := func(name string) string {
		return `
resource "cloudipam_identity_provider" "k" {
  id                = "tfacc-keycloak"
  kind              = "keycloak"
  display_name      = "` + name + `"
  issuer            = "https://id.example.com/realms/a"
  client_id         = "x"
  client_secret_env = "IPAM_OIDC_X"
}`
	}
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{
		{Config: cfg("one")}, {Config: cfg("two")},
		{ResourceName: "cloudipam_identity_provider.k", ImportState: true, ImportStateId: "tfacc-keycloak", ImportStateVerify: true},
	}})
}
