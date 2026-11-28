package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type getFunc = func(ctx context.Context, p path.Path, target any) diag.Diagnostics

type tfGetter interface {
	get(ctx context.Context, f field) (attr.Value, error)
}

type planGetter struct{ get_ getFunc }

func (g planGetter) get(ctx context.Context, f field) (attr.Value, error) {
	return readField(ctx, g.get_, f)
}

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
	id, _ := obj["id"].(string)
	rev, _ := obj["revision"].(float64)
	set("id", types.StringValue(id))
	set("revision", types.Int64Value(int64(rev)))
	if r.spec.parent != "" {
		pid, _ := obj[r.spec.parentKey].(string)
		set(r.spec.parent, types.StringValue(pid))
	}
	if r.spec.recursive {
		var v types.Bool
		diags.Append(prior(ctx, path.Root("recursive_delete"), &v)...)
		set("recursive_delete", v)
	}
	for _, f := range r.spec.fields {
		if f.input {
			var v types.String
			diags.Append(prior(ctx, path.Root(f.name), &v)...)
			set(f.name, v)
			continue
		}
		raw := obj[f.name]
		switch f.kind {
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
