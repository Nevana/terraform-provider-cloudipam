package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type getFunc = func(ctx context.Context, p path.Path, target any) diag.Diagnostics

func readField(ctx context.Context, get getFunc, f field) (attr.Value, error) {
	var d diag.Diagnostics
	var v attr.Value
	switch f.kind {
	case kBool:
		var t types.Bool
		d, v = get(ctx, path.Root(f.name), &t), t
	case kLabels:
		var t types.Map
		d, v = get(ctx, path.Root(f.name), &t), t
	case kInt:
		var t types.Int64
		d, v = get(ctx, path.Root(f.name), &t), t
	default:
		var t types.String
		d, v = get(ctx, path.Root(f.name), &t), t
	}
	if d.HasError() {
		return nil, fmt.Errorf("%s", d.Errors()[0].Detail())
	}
	return v, nil
}

// save writes the API object into state. Attributes the API never returns (prefix_length, recursive_delete)
// keep their prior value.
func (r *genericResource) save(ctx context.Context, obj map[string]any, prior getFunc, st *tfsdk.State, diags *diag.Diagnostics) {
	set := func(name string, v attr.Value) { diags.Append(st.SetAttribute(ctx, path.Root(name), v)...) }
	idField := "id"
	if r.spec.idField != "" {
		idField = r.spec.idField
	}
	id, _ := obj[idField].(string)
	rev, _ := obj["revision"].(float64)
	set("id", types.StringValue(id))
	set("revision", types.Int64Value(int64(rev)))
	if r.spec.parent != "" {
		pid, _ := obj[r.spec.parent].(string)
		set(r.spec.parent, types.StringValue(pid))
	}
	if !r.data { // timeouts is configuration only: keep what the plan or state holds
		var v timeouts.Value
		diags.Append(prior(ctx, path.Root("timeouts"), &v)...)
		set("timeouts", v)
	}
	if r.spec.recursive {
		var v types.Bool
		diags.Append(prior(ctx, path.Root("recursive_delete"), &v)...)
		set("recursive_delete", v)
	}
	for _, f := range r.spec.fields {
		if f.input {
			var v types.Int64
			diags.Append(prior(ctx, path.Root(f.name), &v)...)
			set(f.name, v)
			continue
		}
		raw := obj[f.name]
		switch f.kind {
		case kInt:
			if n, ok := raw.(float64); ok {
				set(f.name, types.Int64Value(int64(n)))
			} else {
				set(f.name, types.Int64Null())
			}
		case kBool:
			b, ok := raw.(bool)
			if !ok {
				set(f.name, types.BoolValue(false))
			} else {
				set(f.name, types.BoolValue(b))
			}
		case kLabels:
			m := map[string]attr.Value{}
			if lm, ok := raw.(map[string]any); ok {
				for k, e := range lm {
					m[k] = types.StringValue(fmt.Sprint(e))
				}
			}
			mv, d := types.MapValue(types.StringType, m)
			diags.Append(d...)
			set(f.name, mv)
		default:
			if s, ok := raw.(string); ok {
				set(f.name, types.StringValue(s))
			} else {
				set(f.name, types.StringNull())
			}
		}
	}
}
