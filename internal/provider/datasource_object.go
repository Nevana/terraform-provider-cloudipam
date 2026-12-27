package provider

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// objectData reads one existing object of a spec by id, or by name (slug for catalog entries) within its parent.
// It fails on zero or several matches, so a reference never silently picks the wrong object.
type objectData struct {
	dsBase
	spec spec
}

// dataSpec is the spec as seen by a data source: no write-only inputs, no recursive_delete.
func dataSpec(s spec) spec {
	var fs []field
	for _, f := range s.fields {
		if !f.input {
			fs = append(fs, f)
		}
	}
	s.fields, s.recursive = fs, false
	return s
}

// key is the attribute that names the object within its parent.
func (d *objectData) key() string {
	if d.spec.idField != "" {
		return d.spec.idField
	}
	return "name"
}

func (d *objectData) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + d.spec.typeName
}

func (d *objectData) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	by := "name"
	if d.spec.idField != "" {
		by = "slug"
	}
	attrs := map[string]schema.Attribute{
		"id":       schema.StringAttribute{Optional: true, Computed: true, Description: "Identifier of the object. Set this or `" + by + "`."},
		"revision": schema.Int64Attribute{Computed: true, Description: "Current revision of the object."},
	}
	if d.spec.parent != "" {
		attrs[d.spec.parent] = schema.StringAttribute{Optional: true, Computed: true,
			Description: "ID of the parent. Required when looking up by `name`."}
	}
	for _, f := range dataSpec(d.spec).fields {
		doc := fieldDocs[f.name]
		switch {
		case f.name == d.key():
			attrs[f.name] = schema.StringAttribute{Optional: true, Computed: true, Description: doc + " Set this or `id` to find the object."}
		case f.kind == kBool:
			attrs[f.name] = schema.BoolAttribute{Computed: true, Description: doc}
		case f.kind == kInt:
			attrs[f.name] = schema.Int64Attribute{Computed: true, Description: doc}
		case f.kind == kLabels:
			attrs[f.name] = schema.MapAttribute{Computed: true, ElementType: types.StringType, Description: doc}
		default:
			attrs[f.name] = schema.StringAttribute{Computed: true, Description: doc}
		}
	}
	resp.Schema = schema.Schema{Attributes: attrs, Description: "Reads an existing " + d.spec.typeName + " by `id` or by `" + by +
		"`; fails when none or several match. " + typeDocs[d.spec.typeName]}
}

func (d *objectData) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id, key, parent types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(d.key()), &key)...)
	if d.spec.parent != "" {
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(d.spec.parent), &parent)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if d.spec.idField != "" && id.ValueString() == "" {
		id = key // catalog entries are identified by their slug
	}
	var obj map[string]any
	var err error
	switch {
	case id.ValueString() != "":
		obj, err = d.c.do(ctx, "GET", d.spec.item(id.ValueString()), nil, 0)
		if err == errNotFound {
			resp.Diagnostics.AddError("Not found", fmt.Sprintf("No %s with id %q.", d.spec.typeName, id.ValueString()))
			return
		}
	case key.ValueString() == "":
		resp.Diagnostics.AddError("Invalid configuration", fmt.Sprintf("Set id or %s.", d.key()))
		return
	case d.spec.parent != "" && parent.ValueString() == "":
		resp.Diagnostics.AddAttributeError(path.Root(d.spec.parent), "Invalid configuration", "The parent id is required when looking up by name.")
		return
	default:
		obj, err = d.find(ctx, parent.ValueString(), key.ValueString())
	}
	if err != nil {
		resp.Diagnostics.AddError("Read failed", err.Error())
		return
	}
	(&genericResource{spec: dataSpec(d.spec), data: true}).save(ctx, obj, req.Config.GetAttribute, &resp.State, &resp.Diagnostics)
}

// find pages through the parent's collection for an exact match on the key.
func (d *objectData) find(ctx context.Context, parent, key string) (map[string]any, error) {
	return findByKey(ctx, d.c, d.spec, parent, key)
}

// findByKey returns the one object of spec in the parent's collection whose name (slug for catalog entries) is key.
func findByKey(ctx context.Context, c *client, s spec, parent, key string) (map[string]any, error) {
	keyField := "name"
	if s.idField != "" {
		keyField = s.idField
	}
	base := s.children(parent)
	found, err := listAll(ctx, c, base, nil)
	if err != nil {
		return nil, err
	}
	found = slices.DeleteFunc(found, func(o map[string]any) bool { return o[keyField] != key })
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("no %s named %q", s.typeName, key)
	case 1:
		return found[0], nil
	}
	return nil, fmt.Errorf("%d %s objects are named %q; look it up by id", len(found), s.typeName, key)
}

// listAll returns the items of all pages of a collection, in the order of the server.
func listAll(ctx context.Context, c *client, p string, query url.Values) ([]map[string]any, error) {
	q := url.Values{"limit": {"500"}}
	maps.Copy(q, query)
	var out []map[string]any
	for {
		page, err := c.do(ctx, "GET", p+"?"+q.Encode(), nil, 0)
		if err != nil {
			return nil, err
		}
		out = append(out, objects(page["items"])...)
		cursor, _ := page["next_cursor"].(string)
		if cursor == "" {
			return out, nil
		}
		q.Set("cursor", cursor)
	}
}
