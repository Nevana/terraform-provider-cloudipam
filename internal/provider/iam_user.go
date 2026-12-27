package provider

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// ── cloudipam_user ──────────────────────────────────────────────────────────

// userResource has no password on purpose: it would end up in the state. Local users are invited instead.
type userResource struct{ iamBase }

type userModel struct {
	ID              types.String `tfsdk:"id"`
	ProviderID      types.String `tfsdk:"provider_id"`
	Email           types.String `tfsdk:"email"`
	DisplayName     types.String `tfsdk:"display_name"`
	IsSuperAdmin    types.Bool   `tfsdk:"is_super_admin"`
	Disabled        types.Bool   `tfsdk:"disabled"`
	ExternalSubject types.String `tfsdk:"external_subject"`
	Invite          types.Bool   `tfsdk:"invite"`
	Revision        types.Int64  `tfsdk:"revision"`
}

const localProvider = "local"

var emailCheck = matches(regexp.MustCompile(`^[^@\s]+@[^@\s]+$`), "an email address", 320)

func (r *userResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_user"
}

func (r *userResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{Description: "A person who signs in, either through an identity provider or, after an invitation by mail, with a password they " +
		"choose themselves. Passwords are never set here. Needs a super admin token.", Attributes: map[string]schema.Attribute{
		"id": schema.StringAttribute{Computed: true, PlanModifiers: idPlan, Description: "UUID assigned by the server; also the import ID."},
		"provider_id": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(localProvider), PlanModifiers: replace,
			Validators: []validator.String{slugCheck}, Description: "ID of the `cloudipam_identity_provider` the user signs in with; default `local`. Changing it replaces the user."},
		"email": schema.StringAttribute{Required: true, Validators: []validator.String{emailCheck},
			Description: "Email address, unique per provider. The identity provider's value replaces it at every sign-in."},
		"display_name": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: idPlan, Validators: stringValidators("user", "display_name"),
			Description: "Name shown in the UI. The identity provider's value replaces it at every sign-in, so leave it out for users of one."},
		"is_super_admin": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), Description: "Whether the user may do everything."},
		"disabled":       schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), Description: "Disabling ends all sessions of the user."},
		"external_subject": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplaceIfConfigured()},
			Description: "Subject of the user at the identity provider (for `entra` the `oid`), so that the first sign-in matches without the email address. " +
				"The server fills it in at the first sign-in. Changing it replaces the user."},
		"invite": schema.BoolAttribute{Optional: true, Description: "Send an invitation by mail when the user is created. Required to create a `local` user. Needs a mail server " +
			"and a cloudipam newer than 0.1.0-alpha.5. Not returned by the server."},
		"revision": schema.Int64Attribute{Computed: true, Description: "Sent as If-Match on update."},
	}}
}

func (r *userResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m userModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.ProviderID.IsUnknown() {
		return
	}
	local := m.ProviderID.IsNull() || m.ProviderID.ValueString() == localProvider
	if !local && m.Invite.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("invite"), "Invalid invitation", "Users of an identity provider sign in there and get no invitation. Remove invite.")
	}
	if local && !m.ExternalSubject.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("external_subject"), "Invalid external subject", "Only users of an identity provider have one. Set provider_id.")
	}
}

// ModifyPlan asks for the invitation only when the user is created: an imported user may have a password already.
func (r *userResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if !req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var m userModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if m.ProviderID.ValueString() == localProvider && !m.Invite.IsUnknown() && !m.Invite.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("invite"), "Missing invitation", "A local user needs a password. Set invite = true to let them "+
			"choose one, or provider_id for a user of an identity provider.")
	}
}

func (m *userModel) fill(obj map[string]any) {
	if email := str(obj, "email"); !strings.EqualFold(email.ValueString(), m.Email.ValueString()) {
		m.Email = email // the server compares addresses without case too
	}
	m.ID, m.ProviderID, m.DisplayName, m.ExternalSubject = str(obj, "id"), str(obj, "provider"), str(obj, "display_name"), str(obj, "external_subject")
	admin, _ := obj["is_super_admin"].(bool)
	disabled, _ := obj["disabled"].(bool)
	rev, _ := obj["revision"].(float64)
	m.IsSuperAdmin, m.Disabled, m.Revision = types.BoolValue(admin), types.BoolValue(disabled), types.Int64Value(int64(rev))
}

func userPath(id string) string { return "/v1/iam/users/" + url.PathEscape(id) }

func (r *userResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m userModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"provider": m.ProviderID.ValueString(), "email": m.Email.ValueString(), "is_super_admin": m.IsSuperAdmin.ValueBool()}
	for name, v := range map[string]types.String{"display_name": m.DisplayName, "external_subject": m.ExternalSubject} {
		if !v.IsNull() && !v.IsUnknown() {
			body[name] = v.ValueString()
		}
	}
	if m.Invite.ValueBool() {
		body["invite"] = true
	}
	obj, err := r.c.do(ctx, "POST", "/v1/iam/users", body, 0)
	if err != nil {
		addCreateError(ctx, &resp.Diagnostics, "user", err, resp.State)
		return
	}
	disable := m.Disabled.ValueBool()
	m.fill(obj)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...) // now, so that the user is not lost if the next request fails
	if !disable {
		return
	}
	if obj, err = r.c.do(ctx, "PATCH", userPath(m.ID.ValueString()), map[string]any{"disabled": true}, m.Revision.ValueInt64()); err != nil {
		resp.Diagnostics.AddError("The user was created but could not be disabled", "The user can sign in. The next apply replaces the user.\n"+err.Error())
		return
	}
	m.fill(obj)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *userResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m userModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	obj, err := r.c.do(ctx, "GET", userPath(m.ID.ValueString()), nil, 0)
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

func (r *userResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, old userModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &old)...)
	if resp.Diagnostics.HasError() {
		return
	}
	obj, err := r.update(ctx, m, old)
	if err != nil {
		addError(ctx, &resp.Diagnostics, "Update failed", err, resp.State)
		return
	}
	m.fill(obj)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// update sends what changed; a change of invite alone concerns the configuration only.
func (r *userResource) update(ctx context.Context, m, old userModel) (map[string]any, error) {
	body := map[string]any{}
	if !m.Email.Equal(old.Email) {
		body["email"] = m.Email.ValueString()
	}
	if !m.DisplayName.IsUnknown() && !m.DisplayName.Equal(old.DisplayName) {
		body["display_name"] = m.DisplayName.ValueString()
	}
	if !m.IsSuperAdmin.Equal(old.IsSuperAdmin) {
		body["is_super_admin"] = m.IsSuperAdmin.ValueBool()
	}
	if !m.Disabled.Equal(old.Disabled) {
		body["disabled"] = m.Disabled.ValueBool()
	}
	if len(body) == 0 {
		return r.c.do(ctx, "GET", userPath(old.ID.ValueString()), nil, 0)
	}
	return r.c.do(ctx, "PATCH", userPath(old.ID.ValueString()), body, old.Revision.ValueInt64())
}

func (r *userResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m userModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if _, err := r.c.do(ctx, "DELETE", userPath(m.ID.ValueString()), nil, 0); err != nil && err != errNotFound {
		resp.Diagnostics.AddError("Delete failed", err.Error()) // the last super admin cannot be deleted
	}
}

func (r *userResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importUUID(ctx, req, resp)
}
