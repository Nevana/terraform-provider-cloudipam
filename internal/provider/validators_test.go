package provider

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestStringChecks(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name  string
		check validator.String
		value types.String
		bad   bool
	}{
		{"cidr ok", cidrCheck, types.StringValue("10.0.0.0/16"), false},
		{"cidr v6 ok", cidrCheck, types.StringValue("fd00:10::/48"), false},
		{"cidr no mask", cidrCheck, types.StringValue("10.0.0.0"), true},
		{"cidr garbage", cidrCheck, types.StringValue("nope"), true},
		{"cidr host bits", cidrCheck, types.StringValue("10.0.0.1/16"), true},
		{"cidr unknown", cidrCheck, types.StringUnknown(), false},
		{"cidr null", cidrCheck, types.StringNull(), false},
		{"slug ok", slugCheck, types.StringValue("core-eu-1"), false},
		{"slug upper", slugCheck, types.StringValue("Core"), true},
		{"slug empty", slugCheck, types.StringValue(""), true},
		{"slug dash end", slugCheck, types.StringValue("a-"), true},
		{"slug too long", slugCheck, types.StringValue(strings.Repeat("a", 64)), true},
		{"dns ok", dnsCheck, types.StringValue("corp.internal"), false},
		{"dns empty label", dnsCheck, types.StringValue("a..b"), true},
		{"length ok", lengthAtMost(3), types.StringValue("abc"), false},
		{"length over", lengthAtMost(3), types.StringValue("abcd"), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			var resp validator.StringResponse
			c.check.ValidateString(ctx, validator.StringRequest{Path: path.Root("x"), ConfigValue: c.value}, &resp)
			if resp.Diagnostics.HasError() != c.bad {
				t.Errorf("error = %v, want %v: %v", resp.Diagnostics.HasError(), c.bad, resp.Diagnostics)
			}
		})
	}
}

func TestPrefixLengthCheck(t *testing.T) {
	for v, bad := range map[int64]bool{0: false, 24: false, 128: false, -1: true, 129: true} {
		var resp validator.Int64Response
		prefixLengthCheck{}.ValidateInt64(context.Background(), validator.Int64Request{Path: path.Root("p"), ConfigValue: types.Int64Value(v)}, &resp)
		if resp.Diagnostics.HasError() != bad {
			t.Errorf("prefix_length %d: error = %v, want %v", v, resp.Diagnostics.HasError(), bad)
		}
	}
}

func TestLabelsCheck(t *testing.T) {
	m := func(k, v string) types.Map {
		return types.MapValueMust(types.StringType, map[string]attr.Value{k: types.StringValue(v)})
	}
	for name, c := range map[string]struct {
		v   types.Map
		bad bool
	}{
		"ok":         {m("team", "a"), false},
		"empty key":  {m("", "a"), true},
		"long key":   {m(strings.Repeat("k", 64), "a"), true},
		"long value": {m("team", strings.Repeat("v", 257)), true},
		"null":       {types.MapNull(types.StringType), false},
	} {
		var resp validator.MapResponse
		labelsCheck{}.ValidateMap(context.Background(), validator.MapRequest{Path: path.Root("labels"), ConfigValue: c.v}, &resp)
		if resp.Diagnostics.HasError() != c.bad {
			t.Errorf("%s: error = %v, want %v", name, resp.Diagnostics.HasError(), c.bad)
		}
	}
}

// terraform validate/plan reports each case before anything is applied.
func TestUnitValidateConfig(t *testing.T) {
	newFake(t)
	stage := func(attrs string) string {
		return `
resource "cloudipam_stage" "s" {
  block_id   = "b"
  stage_type = "prod"
  ` + attrs + `
}`
	}
	for name, c := range map[string]struct{ cfg, err string }{
		"cidr and prefix_length": {stage(`cidr = "10.0.0.0/16"
  prefix_length = 16`), "mutually exclusive"},
		"bad cidr":      {stage(`cidr = "10.0.0.1/16"`), "host bits set"},
		"prefix_length": {stage(`prefix_length = 200`), "between 0 and 128"},
		"bad type":      {strings.Replace(stage(`cidr = "10.0.0.0/16"`), `"prod"`, `"Prod"`, 1), "lower-case slug"},
		"bad label": {stage(`cidr = "10.0.0.0/16"
  labels = { "" = "x" }`), "Label key"},
	} {
		t.Run(name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps:                    []resource.TestStep{{Config: c.cfg, PlanOnly: true, ExpectError: regexp.MustCompile(c.err)}},
			})
		})
	}
}
