package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func TestUpgradePrefixLength(t *testing.T) {
	ctx := context.Background()
	r := &genericResource{spec: specs[2]} // stage
	old := r.schema(true)
	for in, want := range map[string]int64{"24": 24, "": 0} {
		vals := map[string]tftypes.Value{}
		for name, a := range old.Attributes {
			vals[name] = tftypes.NewValue(a.GetType().TerraformType(ctx), nil)
		}
		if in != "" {
			vals["prefix_length"] = tftypes.NewValue(tftypes.String, in)
		}
		raw := tftypes.NewValue(old.Type().TerraformType(ctx), vals)
		cur := r.schema(false)
		resp := resource.UpgradeStateResponse{State: tfsdk.State{Schema: cur, Raw: tftypes.NewValue(cur.Type().TerraformType(ctx), nil)}}
		r.UpgradeState(ctx)[0].StateUpgrader(ctx, resource.UpgradeStateRequest{State: &tfsdk.State{Schema: old, Raw: raw}}, &resp)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		var got types.Int64
		resp.State.GetAttribute(ctx, path.Root("prefix_length"), &got)
		if want == 0 && !got.IsNull() || want != 0 && got.ValueInt64() != want {
			t.Errorf("%q upgraded to %v, want %d", in, got, want)
		}
	}
}

func TestReplacePrefix(t *testing.T) {
	ctx := context.Background()
	r := &genericResource{spec: specs[3]} // subnetwork
	sch := r.schema(false)
	state := func(cidr string) tfsdk.State {
		vals := map[string]tftypes.Value{}
		for name, typ := range sch.Type().TerraformType(ctx).(tftypes.Object).AttributeTypes {
			vals[name] = tftypes.NewValue(typ, nil)
		}
		vals["cidr"] = tftypes.NewValue(tftypes.String, cidr)
		return tfsdk.State{Schema: sch, Raw: tftypes.NewValue(sch.Type().TerraformType(ctx), vals)}
	}
	for _, c := range []struct {
		plan    types.Int64
		replace bool
	}{{types.Int64Value(24), false}, {types.Int64Value(25), true}, {types.Int64Null(), false}} {
		var resp int64planmodifier.RequiresReplaceIfFuncResponse
		replacePrefix(ctx, planmodifier.Int64Request{State: state("10.0.0.0/24"), PlanValue: c.plan}, &resp)
		if resp.RequiresReplace != c.replace {
			t.Errorf("plan %v: replace = %v, want %v", c.plan, resp.RequiresReplace, c.replace)
		}
	}
}
