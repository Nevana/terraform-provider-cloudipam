package provider

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Access control objects (/v1/iam/...). They differ from the hierarchy objects (no revision on roles and groups, a
// token secret that is shown once), so they have their own small resources. Everything here needs a super admin.

type iamBase struct{ c *client }

func (b *iamBase) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if c, ok := req.ProviderData.(*client); ok {
		b.c = c
	}
}

func strings2set(vals []string) types.Set {
	els := make([]attr.Value, 0, len(vals))
	for _, v := range vals {
		els = append(els, types.StringValue(v))
	}
	return types.SetValueMust(types.StringType, els)
}

func set2strings(ctx context.Context, s types.Set, diags *diag.Diagnostics) []string {
	out := []string{}
	if !s.IsNull() && !s.IsUnknown() {
		diags.Append(s.ElementsAs(ctx, &out, false)...)
	}
	return out
}

// importUUID imports an object that is identified by a UUID.
func importUUID(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := strings.ToLower(req.ID)
	if p := uuidCheck.bad(id); p != "" {
		resp.Diagnostics.AddError("Import failed", p)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

func jsonStrings(v any) []string {
	out := []string{}
	l, _ := v.([]any)
	for _, e := range l {
		out = append(out, fmt.Sprint(e))
	}
	return out
}

func str(obj map[string]any, k string) types.String {
	if s, ok := obj[k].(string); ok {
		return types.StringValue(s)
	}
	return types.StringNull()
}

var (
	idPlan   = []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	replace  = []planmodifier.String{stringplanmodifier.RequiresReplace()}
	saNameRE = regexp.MustCompile(`^sa-[a-z0-9]([a-z0-9-]{0,56}[a-z0-9])?$`)
	roleName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
)

func nameCheck(re *regexp.Regexp, what string) []validator.String {
	return []validator.String{matches(re, what, 128)}
}

// ── cloudipam_role ──────────────────────────────────────────────────────────

type roleResource struct{ iamBase }

type roleModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Title       types.String `tfsdk:"title"`
	Description types.String `tfsdk:"description"`
	Permissions types.Set    `tfsdk:"permissions"`
}

func (r *roleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_role"
}

func (r *roleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{Description: "A custom IAM role built from single permissions. Needs a super admin token.", Attributes: map[string]schema.Attribute{
		"id": schema.StringAttribute{Computed: true, PlanModifiers: idPlan, Description: "The role id, `roles/custom.<name>`; also the import ID."},
		"name": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: nameCheck(roleName, "a lower-case name of a-z, 0-9 and -, at most 63 characters"),
			Description: "Name; the role id becomes `roles/custom.<name>`. Changing it replaces the role."},
		"title": schema.StringAttribute{Required: true, Description: "Title shown in the UI, at most 128 characters."},
		"description": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""),
			Description: "Description, at most 512 characters."},
		"permissions": schema.SetAttribute{Required: true, ElementType: types.StringType,
			Description: "Permission names such as `ipam.subnetworks.create`; the valid ones are listed by `GET /v1/iam/permissions`."},
	}}
}

func rolePath(id string) string {
	return "/v1/iam/roles/" + url.PathEscape(strings.TrimPrefix(id, "roles/"))
}

func (m *roleModel) fill(obj map[string]any) {
	m.ID, m.Title, m.Description = str(obj, "id"), str(obj, "title"), str(obj, "description")
	m.Name = types.StringValue(strings.TrimPrefix(m.ID.ValueString(), "roles/custom."))
	m.Permissions = strings2set(jsonStrings(obj["permissions"]))
}

func (r *roleResource) body(ctx context.Context, m roleModel, diags *diag.Diagnostics) map[string]any {
	return map[string]any{"title": m.Title.ValueString(), "description": m.Description.ValueString(), "permissions": set2strings(ctx, m.Permissions, diags)}
}

func (r *roleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m roleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	b := r.body(ctx, m, &resp.Diagnostics)
	b["name"] = m.Name.ValueString()
	obj, err := r.c.do(ctx, "POST", "/v1/iam/roles", b, 0)
	if err != nil {
		addCreateError(ctx, &resp.Diagnostics, "role", err, resp.State)
		return
	}
	m.fill(obj)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *roleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m roleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	obj, err := r.c.do(ctx, "GET", rolePath(m.ID.ValueString()), nil, 0)
	if err == errNotFound {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Read failed", err.Error())
		return
	}
	m.fill(obj)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *roleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m roleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	obj, err := r.c.do(ctx, "PATCH", rolePath(m.ID.ValueString()), r.body(ctx, m, &resp.Diagnostics), 0)
	if err != nil {
		addError(ctx, &resp.Diagnostics, "Update failed", err, resp.State)
		return
	}
	m.fill(obj)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *roleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m roleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if _, err := r.c.do(ctx, "DELETE", rolePath(m.ID.ValueString()), nil, 0); err != nil && err != errNotFound {
		resp.Diagnostics.AddError("Delete failed", err.Error()) // a role that bindings still use answers 409 with the count
	}
}

// ImportState takes `roles/custom.<name>`, `custom.<name>` or just the name.
func (r *roleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	name := strings.TrimPrefix(strings.TrimPrefix(req.ID, "roles/"), "custom.")
	if !roleName.MatchString(name) {
		resp.Diagnostics.AddError("Import failed", fmt.Sprintf("%q is not the id of a custom role, such as roles/custom.reader.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "roles/custom."+name)...)
}

// ── cloudipam_group ─────────────────────────────────────────────────────────

type groupResource struct{ iamBase }

type groupModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	DisplayName types.String `tfsdk:"display_name"`
	Description types.String `tfsdk:"description"`
	Members     types.Set    `tfsdk:"members"`
}

func (r *groupResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_group"
}

func (r *groupResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{Description: "A group of users that roles can be granted to. Needs a super admin token. " +
		"Members synced from an identity provider are kept and not shown; mappings to identity provider groups are not managed here.",
		Attributes: map[string]schema.Attribute{
			"id":           schema.StringAttribute{Computed: true, PlanModifiers: idPlan, Description: "UUID assigned by the server; also the import ID."},
			"name":         schema.StringAttribute{Required: true, Validators: []validator.String{slugCheck}, Description: fieldDocs["name"]},
			"display_name": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""), Validators: stringValidators("group", "display_name"), Description: fieldDocs["display_name"]},
			"description":  schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""), Validators: stringValidators("group", "description"), Description: fieldDocs["description"]},
			"members": schema.SetAttribute{Optional: true, Computed: true, ElementType: types.StringType,
				Description: "User ids of the manually added members. Leave out to manage no members."},
		}}
}

func (m *groupModel) fill(obj map[string]any) {
	m.ID, m.Name, m.DisplayName, m.Description = str(obj, "id"), str(obj, "name"), str(obj, "display_name"), str(obj, "description")
	var manual []string
	ms, _ := obj["members"].([]any)
	for _, e := range ms {
		if o, ok := e.(map[string]any); ok && o["source"] == "manual" {
			manual = append(manual, fmt.Sprint(o["user_id"]))
		}
	}
	m.Members = strings2set(manual)
}

func (r *groupResource) body(ctx context.Context, m groupModel, diags *diag.Diagnostics) map[string]any {
	b := map[string]any{"name": m.Name.ValueString(), "display_name": m.DisplayName.ValueString(), "description": m.Description.ValueString()}
	if !m.Members.IsNull() && !m.Members.IsUnknown() {
		b["members"] = set2strings(ctx, m.Members, diags)
	}
	return b
}

func (r *groupResource) write(ctx context.Context, method, p string, plan tfsdk.Plan, st *tfsdk.State, diags *diag.Diagnostics) {
	var m groupModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return
	}
	obj, err := r.c.do(ctx, method, p, r.body(ctx, m, diags), 0)
	if err != nil {
		if method == "POST" {
			addCreateError(ctx, diags, "group", err, *st)
		} else {
			addError(ctx, diags, "Update failed", err, *st)
		}
		return
	}
	m.fill(obj)
	diags.Append(st.Set(ctx, &m)...)
}

func (r *groupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.write(ctx, "POST", "/v1/iam/groups", req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *groupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	r.write(ctx, "PATCH", "/v1/iam/groups/"+url.PathEscape(id.ValueString()), req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *groupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m groupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	obj, err := r.c.do(ctx, "GET", "/v1/iam/groups/"+url.PathEscape(m.ID.ValueString()), nil, 0)
	if err == errNotFound {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Read failed", err.Error())
		return
	}
	m.fill(obj)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *groupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if _, err := r.c.do(ctx, "DELETE", "/v1/iam/groups/"+url.PathEscape(id.ValueString()), nil, 0); err != nil && err != errNotFound {
		resp.Diagnostics.AddError("Delete failed", err.Error())
	}
}

func (r *groupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importUUID(ctx, req, resp)
}

// ── cloudipam_service_account ───────────────────────────────────────────────

type saResource struct{ iamBase }

type saModel struct {
	ID       types.String `tfsdk:"id"`
	Name     types.String `tfsdk:"name"`
	Disabled types.Bool   `tfsdk:"disabled"`
	Revision types.Int64  `tfsdk:"revision"`
}

func (r *saResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service_account"
}

func (r *saResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{Description: "A service account: a principal for automation that cannot sign in. Grant it a role with the server's " +
		"IAM policy API and give it tokens with `cloudipam_service_account_token`. Needs a super admin token.", Attributes: map[string]schema.Attribute{
		"id":   schema.StringAttribute{Computed: true, PlanModifiers: idPlan, Description: "UUID assigned by the server; also the import ID."},
		"name": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: nameCheck(saNameRE, "a name starting with `sa-` (a-z, 0-9 and -)"), Description: "Name, starting with `sa-`. Changing it replaces the service account."},
		"disabled": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
			Description: "Disabling revokes all its tokens at once."},
		"revision": schema.Int64Attribute{Computed: true, Description: "Sent as If-Match on update."},
	}}
}

func (m *saModel) fill(obj map[string]any) {
	m.ID, m.Name = str(obj, "id"), str(obj, "name")
	d, _ := obj["disabled"].(bool)
	m.Disabled = types.BoolValue(d)
	rev, _ := obj["revision"].(float64)
	m.Revision = types.Int64Value(int64(rev))
}

func (r *saResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m saModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	obj, err := r.c.do(ctx, "POST", "/v1/iam/service-accounts", map[string]any{"name": m.Name.ValueString()}, 0)
	if err != nil {
		addCreateError(ctx, &resp.Diagnostics, "service_account", err, resp.State)
		return
	}
	disable := m.Disabled.ValueBool()
	m.fill(obj)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...) // now, so that the account is not lost if the next request fails
	if !disable {
		return
	}
	obj, err = r.c.do(ctx, "PATCH", "/v1/iam/service-accounts/"+url.PathEscape(m.ID.ValueString()), map[string]any{"disabled": true}, m.Revision.ValueInt64())
	if err != nil {
		resp.Diagnostics.AddError("The service account was created but could not be disabled",
			"It is enabled. The next apply replaces it.\n"+err.Error())
		return
	}
	m.fill(obj)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *saResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m saModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	obj, err := r.c.do(ctx, "GET", "/v1/iam/service-accounts/"+url.PathEscape(m.ID.ValueString()), nil, 0)
	if err == errNotFound {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Read failed", err.Error())
		return
	}
	m.fill(obj)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *saResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, old saModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &old)...)
	if resp.Diagnostics.HasError() {
		return
	}
	obj, err := r.c.do(ctx, "PATCH", "/v1/iam/service-accounts/"+url.PathEscape(old.ID.ValueString()),
		map[string]any{"disabled": m.Disabled.ValueBool()}, old.Revision.ValueInt64())
	if err != nil {
		addError(ctx, &resp.Diagnostics, "Update failed", err, resp.State)
		return
	}
	m.fill(obj)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *saResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m saModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if _, err := r.c.do(ctx, "DELETE", "/v1/iam/service-accounts/"+url.PathEscape(m.ID.ValueString()), nil, 0); err != nil && err != errNotFound {
		resp.Diagnostics.AddError("Delete failed", err.Error())
	}
}

func (r *saResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importUUID(ctx, req, resp)
}

// ── cloudipam_service_account_token ─────────────────────────────────────────

type tokenResource struct{ iamBase }

type tokenModel struct {
	ID               types.String `tfsdk:"id"`
	ServiceAccountID types.String `tfsdk:"service_account_id"`
	Name             types.String `tfsdk:"name"`
	ExpiresInDays    types.Int64  `tfsdk:"expires_in_days"`
	Token            types.String `tfsdk:"token"`
	ExpiresAt        types.String `tfsdk:"expires_at"`
}

func (r *tokenResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service_account_token"
}

func (r *tokenResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{Description: "An API token of a service account. The secret is returned once, when the token is created, and is kept " +
		"in the OpenTofu state (marked sensitive): protect the state. A token that expired or was revoked is removed from the state, so the next " +
		"apply creates a new one. Every argument forces a new token. Needs a super admin token.", Attributes: map[string]schema.Attribute{
		"id":                 schema.StringAttribute{Computed: true, PlanModifiers: idPlan, Description: "Token id."},
		"service_account_id": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{uuidCheck}, Description: "ID of the service account that owns the token."},
		"name":               schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{lengthAtMost(128)}, Description: "Token name, at most 128 characters."},
		"expires_in_days": schema.Int64Attribute{Optional: true, Description: "Lifetime in days, 1 to 365; the server defaults to 90.",
			PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}},
		"token":      schema.StringAttribute{Computed: true, Sensitive: true, PlanModifiers: idPlan, Description: "The token secret (`ipam_t_…`). Empty after an import."},
		"expires_at": schema.StringAttribute{Computed: true, PlanModifiers: idPlan, Description: "When the token expires."},
	}}
}

func (r *tokenResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m tokenModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"name": m.Name.ValueString()}
	if !m.ExpiresInDays.IsNull() {
		body["expires_in_days"] = m.ExpiresInDays.ValueInt64()
	}
	obj, err := r.c.do(ctx, "POST", "/v1/iam/service-accounts/"+url.PathEscape(m.ServiceAccountID.ValueString())+"/tokens", body, 0)
	if err != nil {
		addCreateError(ctx, &resp.Diagnostics, "service_account_token", err, resp.State)
		return
	}
	m.ID, m.Token, m.ExpiresAt = str(obj, "id"), str(obj, "token"), str(obj, "expires_at")
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *tokenResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m tokenModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	list, err := r.c.do(ctx, "GET", "/v1/iam/service-accounts/"+url.PathEscape(m.ServiceAccountID.ValueString())+"/tokens", nil, 0)
	if err == errNotFound {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Read failed", err.Error())
		return
	}
	items, _ := list["items"].([]any)
	for _, it := range items {
		if o, ok := it.(map[string]any); ok && o["id"] == m.ID.ValueString() {
			m.Name, m.ExpiresAt = str(o, "name"), str(o, "expires_at")
			resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
			return
		}
	}
	resp.State.RemoveResource(ctx) // revoked or expired
}

func (r *tokenResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Update not supported", "Every argument of a token forces a new token; this is a provider bug.")
}

func (r *tokenResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m tokenModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	p := "/v1/iam/service-accounts/" + url.PathEscape(m.ServiceAccountID.ValueString()) + "/tokens/" + url.PathEscape(m.ID.ValueString())
	if _, err := r.c.do(ctx, "DELETE", p, nil, 0); err != nil && err != errNotFound {
		resp.Diagnostics.AddError("Delete failed", err.Error())
	}
}

// ImportState takes `<service account id>/<token id>`; the secret cannot be recovered, so token stays empty.
func (r *tokenResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	sa, id, ok := strings.Cut(req.ID, "/")
	if !ok || !uuidRE.MatchString(sa) || !uuidRE.MatchString(id) {
		resp.Diagnostics.AddError("Invalid import ID", `Use "<service account id>/<token id>".`)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("service_account_id"), sa)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
