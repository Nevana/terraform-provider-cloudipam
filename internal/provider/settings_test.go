package provider

import (
	"context"
	"os"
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

// The settings of cloudipam 0.1.0-alpha.6: a list that [] clears, and two checked values.
func TestUnitSettingsOverlapAndReuse(t *testing.T) {
	f := newFake(t)
	f.objs["settings"] = map[string]any{"revision": 1.0, "audit_retention_days": 400.0, "elastic_index": "x", "webhooks": []any{}, "managed_fields": []any{},
		"reuse_delay_days": 0.0, "secondary_range_overlap": "warn", "accepted_overlap_ranges": []any{}}
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{
		{Config: settingsConfig(`secondary_range_overlap = "off"`), ExpectError: regexp.MustCompile(`warn or reject`)},
		{Config: settingsConfig(`accepted_overlap_ranges = ["172.31.0.1/16"]`), ExpectError: regexp.MustCompile(`has\s+host\s+bits\s+set`)},
		{Config: settingsConfig(overlapSettings), Check: checkOverlapSettings},
		{ResourceName: settingsAddr, ImportState: true, ImportStateId: "settings", ImportStateVerify: true},
		{Config: settingsConfig(""), PlanOnly: true}, // left out keeps the server's values
		{Config: settingsConfig("accepted_overlap_ranges = []"), Check: resource.TestCheckResourceAttr(settingsAddr, "accepted_overlap_ranges.#", "0")},
	}})
	p := f.requests("PATCH", "/v1/settings")
	if l, ok := p[len(p)-1].Body["accepted_overlap_ranges"].([]any); !ok || len(l) != 0 {
		t.Errorf("last PATCH = %+v, want an empty list", p[len(p)-1].Body)
	}
}

const overlapSettings = `
reuse_delay_days        = 30
secondary_range_overlap = "reject"
accepted_overlap_ranges = ["172.31.0.0/16", "fd00:10::/48"]`

var checkOverlapSettings = resource.ComposeTestCheckFunc(
	resource.TestCheckResourceAttr(settingsAddr, "reuse_delay_days", "30"),
	resource.TestCheckResourceAttr(settingsAddr, "secondary_range_overlap", "reject"),
	resource.TestCheckTypeSetElemAttr(settingsAddr, "accepted_overlap_ranges.*", "172.31.0.0/16"),
	resource.TestCheckResourceAttr(settingsAddr, "accepted_overlap_ranges.#", "2"))

// Older servers name the setting they do not know; newer ones take all of them, and an email target with a digest.
func TestAccSettingsOverlapAndReuse(t *testing.T) {
	acc(t)
	cur, err := getSettings(context.Background(), newClient(os.Getenv("CLOUDIPAM_URL"), os.Getenv("CLOUDIPAM_TOKEN"), "test", nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cur["reuse_delay_days"]; !ok {
		resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{
			{Config: settingsConfig(overlapSettings), ExpectError: regexp.MustCompile(`does not know\s+reuse_delay_days`)}}})
		return
	}
	mail := func(digest string) string {
		return `
resource "cloudipam_webhook" "mail" {
  name       = "tfacc-digest"
  kind       = "email"
  recipients = ["ops@example.com"]
  ` + digest + `
}`
	}
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{
		{Config: settingsConfig(overlapSettings) + mail("digest = true"),
			Check: resource.ComposeTestCheckFunc(checkOverlapSettings, resource.TestCheckResourceAttr("cloudipam_webhook.mail", "digest", "true"))},
		{ResourceName: settingsAddr, ImportState: true, ImportStateId: "settings", ImportStateVerify: true},
		{ResourceName: "cloudipam_webhook.mail", ImportState: true, ImportStateVerify: true},
		{Config: settingsConfig("reuse_delay_days = 0\nsecondary_range_overlap = \"warn\"\naccepted_overlap_ranges = []") + mail(""),
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(settingsAddr, "accepted_overlap_ranges.#", "0"),
				resource.TestCheckResourceAttr("cloudipam_webhook.mail", "digest", "false"))},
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
