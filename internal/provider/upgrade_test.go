package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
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
