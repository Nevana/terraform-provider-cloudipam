package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// iamSpec describes a data source that reads one user, group, service account or role.
type iamSpec struct {
	typeName   string
	collection string
	key        string // the attribute to look up by besides id; "" for none
	desc       string
	attrs      map[string]schema.Attribute // besides id and key
	values     func(o map[string]any) map[string]attr.Value
}

func computed(desc string) schema.StringAttribute {
	return schema.StringAttribute{Computed: true, Description: desc}
}

func computedBool(desc string) schema.BoolAttribute {
	return schema.BoolAttribute{Computed: true, Description: desc}
}

func boolOf(o map[string]any, k string) types.Bool {
	b, _ := o[k].(bool)
	return types.BoolValue(b)
}

func idsOf(v any, k string) types.Set {
	ids := []string{}
	for _, o := range objects(v) {
		ids = append(ids, str(o, k).ValueString())
	}
	return strings2set(ids)
}

var iamSpecs = []iamSpec{
	{typeName: "user", collection: "/v1/iam/users", key: "email",
		desc: "Reads a user by `id` or `email`. Needs a super admin token, or one that may grant roles on some node.",
		attrs: map[string]schema.Attribute{
			"provider_id":    schema.StringAttribute{Optional: true, Computed: true, Description: "ID of the identity provider the user signs in with, or `local`. Set it when the same address exists at several providers."},
			"display_name":   computed(fieldDocs["display_name"]),
			"is_super_admin": computedBool("Whether the user may do everything."),
			"disabled":       computedBool("Whether the user is locked out."),
			"group_ids":      schema.SetAttribute{Computed: true, ElementType: types.StringType, Description: "IDs of the groups the user belongs to."},
		},
		values: func(o map[string]any) map[string]attr.Value {
			return map[string]attr.Value{"provider_id": str(o, "provider"), "email": str(o, "email"), "display_name": str(o, "display_name"),
				"is_super_admin": boolOf(o, "is_super_admin"), "disabled": boolOf(o, "disabled"), "group_ids": idsOf(o["groups"], "id")}
		}},
	{typeName: "group", collection: "/v1/iam/groups", key: "name",
		desc: "Reads a group by `id` or `name`. By name it needs a super admin token, or one that may grant roles on some node.",
		attrs: map[string]schema.Attribute{
			"display_name": computed(fieldDocs["display_name"]),
			"description":  computed(fieldDocs["description"]),
			"members":      schema.SetAttribute{Computed: true, ElementType: types.StringType, Description: "User ids of all members, also of those synced from an identity provider."},
			"mappings": schema.SetNestedAttribute{Computed: true, Description: "Groups of identity providers whose members join this group.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"provider_id":    computed("ID of the identity provider."),
					"external_group": computed("The group as the identity provider names it."),
				}}},
		},
		values: func(o map[string]any) map[string]attr.Value {
			return map[string]attr.Value{"name": str(o, "name"), "display_name": str(o, "display_name"), "description": str(o, "description"),
				"members": idsOf(o["members"], "user_id"), "mappings": mappings2set(o["mappings"])}
		}},
	{typeName: "service_account", collection: "/v1/iam/service-accounts", key: "name",
		desc:  "Reads a service account by `id` or `name`. Needs a super admin token.",
		attrs: map[string]schema.Attribute{"disabled": computedBool("Whether the service account is disabled.")},
		values: func(o map[string]any) map[string]attr.Value {
			return map[string]attr.Value{"name": str(o, "name"), "disabled": boolOf(o, "disabled")}
		}},
	{typeName: "role", collection: "/v1/iam/roles",
		desc: "Reads a built-in or custom role by its `id`. Every token may read roles.",
		attrs: map[string]schema.Attribute{
			"title":       computed("Title shown in the UI."),
			"description": computed(fieldDocs["description"]),
			"permissions": schema.SetAttribute{Computed: true, ElementType: types.StringType, Description: "Permissions the role grants, for example `ipam.blocks.get`."},
			"builtin":     computedBool("Whether the role comes with cloudipam."),
		},
		values: func(o map[string]any) map[string]attr.Value {
			return map[string]attr.Value{"title": str(o, "title"), "description": str(o, "description"), "permissions": strings2set(jsonStrings(o["permissions"])), "builtin": boolOf(o, "builtin")}
		}},
}

type iamData struct {
	dsBase
	spec iamSpec
}

func (d *iamData) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + d.spec.typeName
}

func (d *iamData) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := map[string]schema.Attribute{}
	for name, a := range d.spec.attrs {
		attrs[name] = a
	}
	if k := d.spec.key; k != "" {
		attrs["id"] = schema.StringAttribute{Optional: true, Computed: true, Description: "ID (a UUID). Set this or `" + k + "`."}
		attrs[k] = schema.StringAttribute{Optional: true, Computed: true, Description: "The " + k + ". Set this or `id`."}
	} else {
		attrs["id"] = schema.StringAttribute{Required: true, Description: "Role id, for example `roles/ipam.viewer` or `roles/custom.reader`."}
	}
	resp.Schema = schema.Schema{Description: d.spec.desc + " Fails when none or several match.", Attributes: attrs}
}

func (d *iamData) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id, key, provider types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...)
	if d.spec.key != "" {
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(d.spec.key), &key)...)
	}
	if d.spec.typeName == "user" {
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("provider_id"), &provider)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if (id.ValueString() == "") == (key.ValueString() == "") {
		problem := "Set id."
		if d.spec.key != "" {
			problem = "Set exactly one of id and " + d.spec.key + "."
		}
		resp.Diagnostics.AddError("Invalid configuration", problem)
		return
	}
	obj, err := d.find(ctx, id.ValueString(), key.ValueString(), provider.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Read failed", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), str(obj, "id"))...)
	for name, v := range d.spec.values(obj) {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(name), v)...)
	}
}

func (d *iamData) find(ctx context.Context, id, key, provider string) (map[string]any, error) {
	typ := strings.ReplaceAll(d.spec.typeName, "_", " ")
	if id != "" {
		obj, err := d.c.do(ctx, "GET", d.spec.collection+"/"+url.PathEscape(strings.TrimPrefix(id, "roles/")), nil, 0)
		if err == nil && provider != "" && str(obj, "provider").ValueString() != provider {
			err = errNotFound
		}
		if err == errNotFound {
			return nil, fmt.Errorf("no %s with the id %q", typ, id)
		}
		if err == nil || d.spec.typeName != "user" || !hasStatus(err, http.StatusForbidden) {
			return obj, err
		}
		// A token that may grant roles can list the users but not read a single one.
	}
	q := url.Values{}
	if d.spec.typeName == "user" {
		if key != "" {
			q.Set("q", key)
		}
		if provider != "" {
			q.Set("provider", provider)
		}
	}
	all, err := listAll(ctx, d.c, d.spec.collection, q)
	if err != nil {
		return nil, err
	}
	var found []map[string]any
	for _, o := range all {
		if id != "" && str(o, "id").ValueString() == id || key != "" && strings.EqualFold(str(o, d.spec.key).ValueString(), key) {
			found = append(found, o)
		}
	}
	what := fmt.Sprintf("the %s %q", d.spec.key, key)
	if id != "" {
		what = fmt.Sprintf("the id %q", id)
	}
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("no %s with %s", typ, what)
	case 1:
		return found[0], nil
	}
	var where []string
	for _, o := range found {
		where = append(where, strings.Trim(str(o, "provider").ValueString()+"/"+str(o, "id").ValueString(), "/"))
	}
	return nil, fmt.Errorf("%d objects of the type %s have %s (%s); set provider_id or id", len(found), typ, what, strings.Join(where, ", "))
}
