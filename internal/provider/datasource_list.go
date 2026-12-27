package provider

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// listData reads all children of a node (all orgs for cloudipam_orgs) that match the filters of the API.
type listData struct {
	dsBase
	spec spec
}

// listFilters are the filters of each list besides labels: the attribute and its query parameter.
var listFilters = map[string][]struct{ name, param, desc string }{
	"org":   {{"search", "q", searchDoc}, {"hyperscaler", "hyperscaler", "Only orgs of this hyperscaler."}},
	"block": {{"search", "q", searchDoc}, {"family", "family", familyDoc}},
	"stage": {{"family", "family", familyDoc}, {"stage_type", "stage_type", "Only stages of this type."}},
	"subnetwork": {{"search", "q", searchDoc}, {"family", "family", familyDoc}, {"region", "region", "Only subnetworks in this region."},
		{"subnet_type", "subnet_type", "Only subnetworks of this type."}},
	"secondary_range": {{"kind", "kind", "Only ranges of this kind."}},
}

const (
	searchDoc = "Only objects whose name contains this text, or that overlap this CIDR."
	familyDoc = "`ipv4` or `ipv6`."
)

func (d *listData) plural() string { return d.spec.typeName + "s" }

func (d *listData) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + d.plural()
}

func (d *listData) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	item := map[string]schema.Attribute{
		"id":       schema.StringAttribute{Computed: true, Description: "Identifier of the object."},
		"revision": schema.Int64Attribute{Computed: true, Description: "Current revision of the object."},
	}
	attrs := map[string]schema.Attribute{
		"labels": schema.MapAttribute{Optional: true, ElementType: types.StringType, Description: "Only objects that have all of these labels, at most 16."},
	}
	desc := "Lists all orgs the token may read."
	if d.spec.parent != "" {
		item[d.spec.parent] = schema.StringAttribute{Computed: true, Description: "ID of the parent."}
		attrs[d.spec.parent] = schema.StringAttribute{Required: true, Validators: []validator.String{uuidCheck}, Description: "ID of the parent whose children are listed."}
		desc = "Lists the " + strings.ReplaceAll(d.plural(), "_", " ") + " of a " + parentType[d.spec.parent] + "."
	}
	for _, f := range listFilters[d.spec.typeName] {
		attrs[f.name] = schema.StringAttribute{Optional: true, Description: f.desc}
	}
	for _, f := range dataSpec(d.spec).fields {
		doc := fieldDocs[f.name]
		switch f.kind {
		case kBool:
			item[f.name] = schema.BoolAttribute{Computed: true, Description: doc}
		case kInt:
			item[f.name] = schema.Int64Attribute{Computed: true, Description: doc}
		case kLabels:
			item[f.name] = schema.MapAttribute{Computed: true, ElementType: types.StringType, Description: doc}
		default:
			item[f.name] = schema.StringAttribute{Computed: true, Description: doc}
		}
	}
	attrs[d.plural()] = schema.ListNestedAttribute{Computed: true, NestedObject: schema.NestedAttributeObject{Attributes: item},
		Description: "The objects found, in the order of the server; empty when there are none. They have the attributes of the data source `cloudipam_" + d.spec.typeName + "`."}
	resp.Schema = schema.Schema{Attributes: attrs, Description: desc + " All filters must match."}
}

func (d *listData) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	resp.State.Raw = req.Config.Raw
	q := url.Values{}
	for _, f := range listFilters[d.spec.typeName] {
		var v types.String
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(f.name), &v)...)
		if v.ValueString() != "" {
			q.Set(f.param, v.ValueString())
		}
	}
	var labels map[string]types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("labels"), &labels)...)
	selector, problem := labelSelector(labels)
	if problem != "" {
		resp.Diagnostics.AddAttributeError(path.Root("labels"), "Invalid label filter", problem)
	}
	if selector != "" {
		q.Set("label", selector)
	}
	var parent types.String
	if d.spec.parent != "" {
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(d.spec.parent), &parent)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	found, err := listAll(ctx, d.c, d.spec.children(parent.ValueString()), q)
	if err != nil {
		if err == errNotFound {
			err = fmt.Errorf("no %s with id %q", parentType[d.spec.parent], parent.ValueString())
		}
		resp.Diagnostics.AddError("Read failed", err.Error())
		return
	}
	s := dataSpec(d.spec)
	typ := itemType(s)
	items := make([]attr.Value, 0, len(found))
	for _, o := range found {
		items = append(items, itemValue(s, typ, o))
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(d.plural()), types.ListValueMust(typ, items))...)
}

// labelSelector writes labels as the selector of the API, which has no way to quote its separators.
func labelSelector(labels map[string]types.String) (selector, problem string) {
	terms := make([]string, 0, len(labels))
	for k, v := range labels {
		if val := v.ValueString(); k == "" || strings.ContainsAny(k, "=!, ") || strings.Contains(val, ",") || strings.HasPrefix(val, "=") || strings.Contains(val, "!=") ||
			strings.Contains(val, "==") || strings.TrimSpace(val) != val {
			return "", fmt.Sprintf("The server cannot filter by the label %q = %q: keys must not contain =, !, commas or spaces, and values no commas, != or ==, "+
				"nor start with = or start or end with a space.", k, val)
		}
		terms = append(terms, k+"="+v.ValueString())
	}
	slices.Sort(terms)
	return strings.Join(terms, ","), ""
}

// itemType and itemValue convert an API object to an element of the list.
func itemType(s spec) types.ObjectType {
	t := map[string]attr.Type{"id": types.StringType, "revision": types.Int64Type}
	if s.parent != "" {
		t[s.parent] = types.StringType
	}
	for _, f := range s.fields {
		switch f.kind {
		case kBool:
			t[f.name] = types.BoolType
		case kInt:
			t[f.name] = types.Int64Type
		case kLabels:
			t[f.name] = types.MapType{ElemType: types.StringType}
		default:
			t[f.name] = types.StringType
		}
	}
	return types.ObjectType{AttrTypes: t}
}

func itemValue(s spec, typ types.ObjectType, o map[string]any) attr.Value {
	rev, _ := o["revision"].(float64)
	vals := map[string]attr.Value{"id": str(o, "id"), "revision": types.Int64Value(int64(rev))}
	if s.parent != "" {
		vals[s.parent] = str(o, s.parent)
	}
	for _, f := range s.fields {
		vals[f.name] = apiValue(f, o[f.name])
	}
	return types.ObjectValueMust(typ.AttrTypes, vals)
}
