package provider

import (
	"context"
	"net/url"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/float64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// ── cloudipam_identity_provider ─────────────────────────────────────────────

var kindRE = regexp.MustCompile(`^(google|entra|oidc)$`)

type idpResource struct{ iamBase }

type idpModel struct {
	ID               types.String `tfsdk:"id"`
	Kind             types.String `tfsdk:"kind"`
	DisplayName      types.String `tfsdk:"display_name"`
	Issuer           types.String `tfsdk:"issuer"`
	ClientID         types.String `tfsdk:"client_id"`
	ClientSecretEnv  types.String `tfsdk:"client_secret_env"`
	TenantID         types.String `tfsdk:"tenant_id"`
	AllowedDomains   types.Set    `tfsdk:"allowed_domains"`
	GroupsClaim      types.String `tfsdk:"groups_claim"`
	AutoProvision    types.Bool   `tfsdk:"auto_provision"`
	Enabled          types.Bool   `tfsdk:"enabled"`
	SecretConfigured types.Bool   `tfsdk:"secret_configured"`
	RedirectURI      types.String `tfsdk:"redirect_uri"`
	Revision         types.Int64  `tfsdk:"revision"`
}

func (r *idpResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_identity_provider"
}

func (r *idpResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	// The server derives issuer (google, entra) and tenant_id, so they are computed when left out.
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{Description: "A sign-in provider (Google, Entra ID or generic OIDC). Needs a super admin token. " +
		"The client secret is never stored: `client_secret_env` names an environment variable on the cloud-ipam server.",
		Attributes: map[string]schema.Attribute{
			"id":                schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{slugCheck}, Description: "Provider id (a slug) and import ID. Changing it replaces the provider."},
			"kind":              schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: nameCheck(kindRE, "google, entra or oidc"), Description: "`google`, `entra` or `oidc`. Changing it replaces the provider."},
			"display_name":      schema.StringAttribute{Required: true, Description: "Name shown on the sign-in page, at most 128 characters."},
			"issuer":            schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keep, Description: "Issuer URL; required for `oidc` (https), fixed for the other kinds."},
			"client_id":         schema.StringAttribute{Required: true, Description: "OAuth client id."},
			"client_secret_env": schema.StringAttribute{Required: true, Description: "Name of the server environment variable that holds the client secret, e.g. `IPAM_OIDC_GOOGLE_SECRET`."},
			"tenant_id":         schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keep, Description: "Tenant id; required for `entra`."},
			"allowed_domains": schema.SetAttribute{Optional: true, Computed: true, ElementType: types.StringType, Default: setdefault.StaticValue(types.SetValueMust(types.StringType, nil)),
				Description: "E-mail domains that may sign in; empty allows all."},
			"groups_claim":      schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("groups"), Description: "Token claim that lists the user's groups."},
			"auto_provision":    schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), Description: "Create users on first sign-in. Off means users must be pre-provisioned."},
			"enabled":           schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), Description: "Whether users can sign in with this provider."},
			"secret_configured": schema.BoolAttribute{Computed: true, Description: "Whether the secret variable is set on the server."},
			"redirect_uri":      schema.StringAttribute{Computed: true, PlanModifiers: keep, Description: "Register this URI at the provider."},
			"revision":          schema.Int64Attribute{Computed: true, Description: "Sent as If-Match on update."},
		}}
}

func (m *idpModel) fill(obj map[string]any) {
	m.ID, m.Kind, m.DisplayName, m.Issuer, m.ClientID = str(obj, "id"), str(obj, "kind"), str(obj, "display_name"), str(obj, "issuer"), str(obj, "client_id")
	m.ClientSecretEnv, m.TenantID, m.GroupsClaim, m.RedirectURI = str(obj, "client_secret_env"), str(obj, "tenant_id"), str(obj, "groups_claim"), str(obj, "redirect_uri")
	m.AllowedDomains = strings2set(jsonStrings(obj["allowed_domains"]))
	ap, _ := obj["auto_provision"].(bool)
	en, _ := obj["enabled"].(bool)
	sc, _ := obj["secret_configured"].(bool)
	rev, _ := obj["revision"].(float64)
	m.AutoProvision, m.Enabled, m.SecretConfigured, m.Revision = types.BoolValue(ap), types.BoolValue(en), types.BoolValue(sc), types.Int64Value(int64(rev))
}

// body sends set optional strings only; on update a removed one becomes null, which clears it (merge patch).
func (r *idpResource) body(ctx context.Context, m idpModel, create bool, diags *diag.Diagnostics) map[string]any {
	b := map[string]any{"display_name": m.DisplayName.ValueString(), "client_id": m.ClientID.ValueString(),
		"client_secret_env": m.ClientSecretEnv.ValueString(), "allowed_domains": set2strings(ctx, m.AllowedDomains, diags),
		"groups_claim": m.GroupsClaim.ValueString(), "auto_provision": m.AutoProvision.ValueBool(), "enabled": m.Enabled.ValueBool()}
	for k, v := range map[string]types.String{"issuer": m.Issuer, "tenant_id": m.TenantID} {
		if !v.IsNull() && !v.IsUnknown() {
			b[k] = v.ValueString()
		}
	}
	if create {
		b["id"], b["kind"] = m.ID.ValueString(), m.Kind.ValueString()
	}
	return b
}

func (r *idpResource) write(ctx context.Context, method, p string, create bool, ifMatch int64, plan tfsdk.Plan, st *tfsdk.State, diags *diag.Diagnostics) {
	var m idpModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return
	}
	obj, err := r.c.do(ctx, method, p, r.body(ctx, m, create, diags), ifMatch)
	if err != nil {
		diags.AddError("Write failed", err.Error()) // 422 names the field, e.g. a missing tenant_id for entra
		return
	}
	m.fill(obj)
	diags.Append(st.Set(ctx, &m)...)
}

func idpPath(id string) string { return "/v1/iam/identity-providers/" + url.PathEscape(id) }

func (r *idpResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.write(ctx, "POST", "/v1/iam/identity-providers", true, 0, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *idpResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var old idpModel
	resp.Diagnostics.Append(req.State.Get(ctx, &old)...)
	r.write(ctx, "PATCH", idpPath(old.ID.ValueString()), false, old.Revision.ValueInt64(), req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *idpResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m idpModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	obj, err := r.c.do(ctx, "GET", idpPath(m.ID.ValueString()), nil, 0)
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

func (r *idpResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m idpModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if _, err := r.c.do(ctx, "DELETE", idpPath(m.ID.ValueString()), nil, 0); err != nil && err != errNotFound {
		resp.Diagnostics.AddError("Delete failed", err.Error()) // 409 while users still sign in with it
	}
}

func (r *idpResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// ── cloudipam_settings ──────────────────────────────────────────────────────

// settingFields are the scalar global settings (/v1/settings). Webhooks are not managed here: they replace the whole
// list and name server variables, so they need a resource of their own.
var settingFields = []struct {
	name string
	kind byte // f float, i integer, b bool, s string
	desc string
}{
	{"utilization_warning_threshold", 'f', "Share (0 to 1, exclusive) of used addresses that raises a warning."},
	{"utilization_critical_threshold", 'f', "Share that raises a critical alert; greater than the warning threshold, at most 1."},
	{"alert_eval_interval_seconds", 'i', "Seconds between alert evaluations (10 to 3600)."},
	{"audit_retention_days", 'i', "Days to keep audit events; 0 keeps them forever."},
	{"trash_retention_days", 'i', "Days a deleted org, block or stage can be restored; 0 deletes at once."},
	{"capacity_exhaustion_alert_days", 'i', "Warn when a block or stage is forecast to be full within this many days; 0 turns it off."},
	{"protect_new_blocks", 'b', "New blocks get deletion protection unless the create request says otherwise."},
	{"require_mfa_local_admins", 'b', "Local super admins must set up two-factor sign-in before using anything else."},
	{"webhook_allow_private_targets", 'b', "Let webhooks reach private, loopback and link-local addresses."},
	{"alertmanager_url", 's', "Base URL of an Alertmanager to push alerts to."},
	{"elastic_url", 's', "Base URL of Elasticsearch for the audit log export."},
	{"elastic_index", 's', "Elastic index or data stream."},
	{"elastic_api_key_env", 's', "Name of the server variable holding the Elastic API key (`IPAM_LOG_EXPORT_...`)."},
	{"splunk_hec_url", 's', "Splunk HTTP Event Collector base URL for the audit log export."},
	{"splunk_token_env", 's', "Name of the server variable holding the HEC token (`IPAM_LOG_EXPORT_...`)."},
	{"splunk_index", 's', "Splunk index; leave out for the token's default."},
	{"splunk_sourcetype", 's', "Splunk sourcetype."},
	{"log_export_batch_size", 'i', "Audit events per request to a sink (1 to 5000)."},
	{"log_export_interval_seconds", 'i', "Seconds between export rounds (1 to 3600)."},
}

type settingsResource struct{ iamBase }

func (r *settingsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_settings"
}

func (r *settingsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"id":       schema.StringAttribute{Computed: true, PlanModifiers: idPlan, Description: "Always `settings`; also the import ID."},
		"revision": schema.Int64Attribute{Computed: true, Description: "Sent as If-Match on update."},
	}
	for _, f := range settingFields {
		// Optional and computed: a setting left out keeps the server's value (shortcut: it cannot be reset to null or
		// the default by removing it; set the value instead).
		switch f.kind {
		case 'f':
			attrs[f.name] = schema.Float64Attribute{Optional: true, Computed: true, Description: f.desc, PlanModifiers: []planmodifier.Float64{float64planmodifier.UseStateForUnknown()}}
		case 'i':
			attrs[f.name] = schema.Int64Attribute{Optional: true, Computed: true, Description: f.desc, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}}
		case 'b':
			attrs[f.name] = schema.BoolAttribute{Optional: true, Computed: true, Description: f.desc, PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}}
		default:
			attrs[f.name] = schema.StringAttribute{Optional: true, Computed: true, Description: f.desc, PlanModifiers: idPlan}
		}
	}
	resp.Schema = schema.Schema{Description: "The global settings of cloud-ipam (a single object). Needs an admin token. " +
		"Destroying it only removes it from the state; the server keeps the values. Settings fixed by the deployment (`IPAM_MANAGED_SETTINGS`) cannot be changed here.",
		Attributes: attrs}
}

// body collects the configured settings of the plan.
func settingsBody(ctx context.Context, plan tfsdk.Plan, diags *diag.Diagnostics) map[string]any {
	b := map[string]any{}
	for _, f := range settingFields {
		p := path.Root(f.name)
		switch f.kind {
		case 'f':
			var v types.Float64
			diags.Append(plan.GetAttribute(ctx, p, &v)...)
			if !v.IsNull() && !v.IsUnknown() {
				b[f.name] = v.ValueFloat64()
			}
		case 'i':
			var v types.Int64
			diags.Append(plan.GetAttribute(ctx, p, &v)...)
			if !v.IsNull() && !v.IsUnknown() {
				b[f.name] = v.ValueInt64()
			}
		case 'b':
			var v types.Bool
			diags.Append(plan.GetAttribute(ctx, p, &v)...)
			if !v.IsNull() && !v.IsUnknown() {
				b[f.name] = v.ValueBool()
			}
		default:
			var v types.String
			diags.Append(plan.GetAttribute(ctx, p, &v)...)
			if !v.IsNull() && !v.IsUnknown() {
				b[f.name] = v.ValueString()
			}
		}
	}
	return b
}

// setSettings writes the server's answer into the state.
func setSettings(ctx context.Context, obj map[string]any, st *tfsdk.State, diags *diag.Diagnostics) {
	rev, _ := obj["revision"].(float64)
	diags.Append(st.SetAttribute(ctx, path.Root("id"), "settings")...)
	diags.Append(st.SetAttribute(ctx, path.Root("revision"), int64(rev))...)
	for _, f := range settingFields {
		p := path.Root(f.name)
		n, _ := obj[f.name].(float64)
		b, _ := obj[f.name].(bool)
		switch f.kind {
		case 'f':
			diags.Append(st.SetAttribute(ctx, p, types.Float64Value(n))...)
		case 'i':
			diags.Append(st.SetAttribute(ctx, p, types.Int64Value(int64(n)))...)
		case 'b':
			diags.Append(st.SetAttribute(ctx, p, types.BoolValue(b))...)
		default:
			diags.Append(st.SetAttribute(ctx, p, str(obj, f.name))...)
		}
	}
}

func (r *settingsResource) apply(ctx context.Context, plan tfsdk.Plan, st *tfsdk.State, diags *diag.Diagnostics) {
	cur, err := r.c.do(ctx, "GET", "/v1/settings", nil, 0) // the current revision for If-Match
	if err != nil {
		diags.AddError("Read failed", err.Error())
		return
	}
	rev, _ := cur["revision"].(float64)
	obj, err := r.c.do(ctx, "PATCH", "/v1/settings", settingsBody(ctx, plan, diags), int64(rev))
	if err != nil {
		diags.AddError("Write failed", err.Error())
		return
	}
	st.Raw = plan.Raw
	setSettings(ctx, obj, st, diags)
}

func (r *settingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *settingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *settingsResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	obj, err := r.c.do(ctx, "GET", "/v1/settings", nil, 0)
	if err != nil {
		resp.Diagnostics.AddError("Read failed", err.Error())
		return
	}
	setSettings(ctx, obj, &resp.State, &resp.Diagnostics)
}

func (r *settingsResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *settingsResource) ImportState(ctx context.Context, _ resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "settings")...)
}
