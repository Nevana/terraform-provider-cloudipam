package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/attr"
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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// ── cloudipam_identity_provider ─────────────────────────────────────────────

var (
	kindRE = regexp.MustCompile(`^(google|entra|okta|auth0|keycloak|gitlab|oidc)$`)
	// needsIssuer are the kinds whose issuer the server cannot know.
	needsIssuer = map[string]bool{"okta": true, "auth0": true, "keycloak": true, "oidc": true}
)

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
	resp.Schema = schema.Schema{Description: "A sign-in provider (Google, Entra ID, Okta, Auth0, Keycloak, GitLab or generic OIDC). Needs a super admin token. " +
		"The client secret is never stored: `client_secret_env` names an environment variable on the cloudipam server.",
		Attributes: map[string]schema.Attribute{
			"id":                schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{slugCheck}, Description: "Provider id (a slug) and import ID. Changing it replaces the provider."},
			"kind":              schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: nameCheck(kindRE, "google, entra, okta, auth0, keycloak, gitlab or oidc"), Description: "`google`, `entra`, `okta`, `auth0`, `keycloak`, `gitlab` or `oidc`; the server allows one provider of each kind. Changing it replaces the provider."},
			"display_name":      schema.StringAttribute{Required: true, Description: "Name shown on the sign-in page, at most 128 characters."},
			"issuer":            schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keep, Description: "Issuer URL (https); required for `okta`, `auth0`, `keycloak` and `oidc`. `gitlab` defaults to `https://gitlab.com`; the server knows the one of `google` and `entra`."},
			"client_id":         schema.StringAttribute{Required: true, Description: "OAuth client id."},
			"client_secret_env": schema.StringAttribute{Required: true, Description: "Name of the server environment variable that holds the client secret, e.g. `IPAM_OIDC_GOOGLE_SECRET`."},
			"tenant_id":         schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keep, Description: "Tenant id; required for `entra`."},
			"allowed_domains": schema.SetAttribute{Optional: true, Computed: true, ElementType: types.StringType, Default: setdefault.StaticValue(types.SetValueMust(types.StringType, nil)),
				Validators: []validator.Set{eachString{domainCheck}}, Description: "E-mail domains that may sign in, in lower case; empty allows all."},
			"groups_claim":      schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("groups"), Description: "Token claim that lists the user's groups."},
			"auto_provision":    schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), Description: "Create users on first sign-in. Off means users must be pre-provisioned."},
			"enabled":           schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), Description: "Whether users can sign in with this provider."},
			"secret_configured": schema.BoolAttribute{Computed: true, Description: "Whether the secret variable is set on the server."},
			"redirect_uri":      schema.StringAttribute{Computed: true, PlanModifiers: keep, Description: "Register this URI at the provider."},
			"revision":          schema.Int64Attribute{Computed: true, Description: "Sent as If-Match on update."},
		}}
}

// ValidateConfig reports what the kind needs while planning. Unknown values pass; the server checks them.
func (r *idpResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var kind, issuer, tenant types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("kind"), &kind)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("issuer"), &issuer)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("tenant_id"), &tenant)...)
	missing := func(v types.String) bool { return !v.IsUnknown() && v.ValueString() == "" }
	if needsIssuer[kind.ValueString()] && missing(issuer) {
		resp.Diagnostics.AddAttributeError(path.Root("issuer"), "Missing issuer", "issuer is required for the kind "+kind.ValueString()+".")
	}
	if kind.ValueString() == "entra" && missing(tenant) {
		resp.Diagnostics.AddAttributeError(path.Root("tenant_id"), "Missing tenant id", "tenant_id is required for the kind entra.")
	}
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
	for _, d := range set2strings(ctx, m.AllowedDomains, diags) { // values that were unknown while planning
		if p := domainCheck.bad(d); p != "" {
			diags.AddAttributeError(path.Root("allowed_domains"), "Invalid value", p)
			return
		}
	}
	obj, err := r.c.do(ctx, method, p, r.body(ctx, m, create, diags), ifMatch)
	if err != nil {
		if create {
			addCreateError(ctx, diags, "identity_provider", err, *st)
		} else {
			addError(ctx, diags, "Update failed", err, *st)
		}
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
	if p := slugCheck.bad(req.ID); p != "" {
		resp.Diagnostics.AddError("Import failed", p)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// ── cloudipam_settings ──────────────────────────────────────────────────────

// settingFields are the global settings (/v1/settings). Webhooks are not managed here: they are a
// list, whose entries are resources of their own (cloudipam_webhook).
var settingFields = []struct {
	name string
	kind byte // f float, i integer, b bool, s string, c string that "" clears (null on the server), j JSON text, cleared like c, l set of CIDRs, w warn or reject
	desc string
}{
	{"utilization_warning_threshold", 'f', "Share (0 to 1, exclusive) of used addresses that raises a warning."},
	{"utilization_critical_threshold", 'f', "Share that raises a critical alert; greater than the warning threshold, at most 1."},
	{"alert_eval_interval_seconds", 'i', "Seconds between alert evaluations (10 to 3600)."},
	{"audit_retention_days", 'i', "Days to keep audit events; 0 keeps them forever."},
	{"trash_retention_days", 'i', "Days a deleted org, block, stage or, since cloudipam 0.1.0-alpha.6, subnetwork can be restored; 0 deletes at once."},
	{"capacity_exhaustion_alert_days", 'i', "Warn when a block or stage is forecast to be full within this many days; 0 turns it off."},
	{"protect_new_blocks", 'b', "New blocks get deletion protection unless the create request says otherwise."},
	{"require_mfa_local_admins", 'b', "Local super admins must set up two-factor sign-in before using anything else."},
	{"webhook_allow_private_targets", 'b', "Let webhooks reach private, loopback and link-local addresses."},
	{"alertmanager_url", 'c', "Base URL of an Alertmanager to push alerts to. An empty string clears it."},
	{"elastic_url", 'c', "Base URL of Elasticsearch for the audit log export. An empty string clears it."},
	{"elastic_index", 's', "Elastic index or data stream."},
	{"elastic_api_key_env", 'c', "Name of the server variable holding the Elastic API key (`IPAM_LOG_EXPORT_...`). An empty string clears it."},
	{"splunk_hec_url", 'c', "Splunk HTTP Event Collector base URL for the audit log export. An empty string clears it."},
	{"splunk_token_env", 'c', "Name of the server variable holding the HEC token (`IPAM_LOG_EXPORT_...`). An empty string clears it."},
	{"splunk_index", 'c', "Splunk index. An empty string clears it, which means the token's default."},
	{"splunk_sourcetype", 's', "Splunk sourcetype."},
	{"log_export_batch_size", 'i', "Audit events per request to a sink (1 to 5000)."},
	{"log_export_interval_seconds", 'i', "Seconds between export rounds (1 to 3600)."},
	{"invite_valid_hours", 'i', "Hours an invitation by mail is valid (1 to 720). Needs cloudipam 0.1.0-alpha.6 or newer."},
	{"reuse_delay_days", 'i', "Days (0 to 365) the range of a deleted subnetwork waits before `prefix_length` and `cloudipam_next_available` hand it out " +
		"again; 0 is off. An explicit `cidr` may use it at once. Needs cloudipam 0.1.0-alpha.6 or newer."},
	{"secondary_range_overlap", 'w', "What happens when a secondary range overlaps another subnetwork of its block, or a secondary range of one: `warn` allows it " +
		"and raises an alert, `reject` refuses it. Needs cloudipam 0.1.0-alpha.6 or newer."},
	{"accepted_overlap_ranges", 'l', "Ranges in CIDR notation that several orgs may use, such as `172.31.0.0/16`, at most 100. Overlaps inside them raise no alert. " +
		"The list replaces the one on the server; an empty list clears it. Needs cloudipam 0.1.0-alpha.6 or newer."},
	{"dashboard_default_layout", 'j', "Dashboard of users who have not arranged their own: a JSON list of panels, each with `panel`, `x`, `y`, `w` and `h`. " +
		"Write it with `jsonencode`. An empty string restores the built-in layout."},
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
		// Optional and computed: a setting left out keeps the server's value (it is not reset by
		// removing it; set the value, or "" where the server allows none).
		switch f.kind {
		case 'f':
			attrs[f.name] = schema.Float64Attribute{Optional: true, Computed: true, Description: f.desc, PlanModifiers: []planmodifier.Float64{float64planmodifier.UseStateForUnknown()}}
		case 'i':
			attrs[f.name] = schema.Int64Attribute{Optional: true, Computed: true, Description: f.desc, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}}
		case 'b':
			attrs[f.name] = schema.BoolAttribute{Optional: true, Computed: true, Description: f.desc, PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}}
		case 's':
			attrs[f.name] = schema.StringAttribute{Optional: true, Computed: true, Description: f.desc, PlanModifiers: idPlan, Validators: []validator.String{notEmpty}}
		case 'w':
			attrs[f.name] = schema.StringAttribute{Optional: true, Computed: true, Description: f.desc, PlanModifiers: idPlan, Validators: []validator.String{warnOrReject}}
		case 'l':
			attrs[f.name] = schema.SetAttribute{Optional: true, Computed: true, ElementType: types.StringType, Description: f.desc,
				PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()}, Validators: []validator.Set{eachString{cidrCheck}}}
		case 'j':
			attrs[f.name] = schema.StringAttribute{Optional: true, Computed: true, Description: f.desc, PlanModifiers: idPlan, Validators: []validator.String{jsonList}}
		default:
			attrs[f.name] = schema.StringAttribute{Optional: true, Computed: true, Description: f.desc, PlanModifiers: idPlan}
		}
	}
	resp.Schema = schema.Schema{Description: "The global settings of cloudipam (a single object). Needs a super admin token. A setting that is left out keeps the server's value. " +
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
		case 'l':
			var v types.Set
			diags.Append(plan.GetAttribute(ctx, p, &v)...)
			if !v.IsNull() && !v.IsUnknown() {
				b[f.name] = append([]string{}, set2strings(ctx, v, diags)...) // [] clears, null is refused
			}
		default:
			var v types.String
			diags.Append(plan.GetAttribute(ctx, p, &v)...)
			switch {
			case v.IsNull() || v.IsUnknown():
			case f.kind != 's' && f.kind != 'w' && v.ValueString() == "":
				b[f.name] = nil
			case f.kind == 'j':
				b[f.name] = json.RawMessage(v.ValueString())
			default:
				b[f.name] = v.ValueString()
			}
		}
	}
	return b
}

var (
	notEmpty = stringCheck{desc: "not empty", bad: func(s string) string {
		if s == "" {
			return "must not be empty. Leave the setting out to keep the server's value."
		}
		return ""
	}}
	warnOrReject = matches(regexp.MustCompile(`^(warn|reject)$`), "warn or reject", 6)
	jsonList     = stringCheck{desc: "a JSON list, or empty", bad: func(s string) string {
		var l []any
		if s != "" && (json.Unmarshal([]byte(s), &l) != nil || len(l) == 0) {
			return "must be a JSON list with at least one panel, or an empty string for the built-in layout."
		}
		return ""
	}}
)

// equalJSON compares two JSON texts by content.
func equalJSON(a, b string) bool {
	var x, y any
	return json.Unmarshal([]byte(a), &x) == nil && json.Unmarshal([]byte(b), &y) == nil && reflect.DeepEqual(x, y)
}

// setSettings writes the server's answer into the state. prior is the plan or the state before.
func setSettings(ctx context.Context, obj map[string]any, prior getFunc, st *tfsdk.State, diags *diag.Diagnostics) {
	rev, _ := obj["revision"].(float64)
	vals := map[string]attr.Value{"id": types.StringValue("settings"), "revision": types.Int64Value(int64(rev))}
	for _, f := range settingFields {
		n, isNum := obj[f.name].(float64)
		b, isBool := obj[f.name].(bool)
		switch f.kind { // a setting the server does not know is null, never 0 or false
		case 'f':
			vals[f.name] = types.Float64Null()
			if isNum {
				vals[f.name] = types.Float64Value(n)
			}
		case 'i':
			vals[f.name] = types.Int64Null()
			if isNum {
				vals[f.name] = types.Int64Value(int64(n))
			}
		case 'b':
			vals[f.name] = types.BoolNull()
			if isBool {
				vals[f.name] = types.BoolValue(b)
			}
		case 's', 'w':
			vals[f.name] = str(obj, f.name)
		case 'l':
			vals[f.name] = types.SetNull(types.StringType)
			if obj[f.name] != nil {
				vals[f.name] = strings2set(jsonStrings(obj[f.name]))
			}
		default:
			v := str(obj, f.name)
			var old types.String
			diags.Append(prior(ctx, path.Root(f.name), &old)...)
			if raw := obj[f.name]; f.kind == 'j' && raw != nil {
				text, _ := json.Marshal(raw)
				if v = types.StringValue(string(text)); equalJSON(old.ValueString(), v.ValueString()) {
					v = old
				}
			}
			if v.IsNull() && !old.IsNull() && !old.IsUnknown() && old.ValueString() == "" {
				v = old // cleared with ""
			}
			vals[f.name] = v
		}
	}
	for name, v := range vals {
		diags.Append(st.SetAttribute(ctx, path.Root(name), v)...)
	}
}

// getSettings reads the settings. To everyone but super admins the server shows only a few of them, which must not be
// mistaken for all.
func getSettings(ctx context.Context, c *client) (map[string]any, error) {
	obj, err := c.do(ctx, "GET", "/v1/settings", nil, 0)
	if err != nil {
		return nil, err
	}
	if _, ok := obj["audit_retention_days"]; !ok {
		return nil, errors.New("the server hides most settings from this token; reading and changing them needs the token of a super admin")
	}
	return obj, nil
}

func (r *settingsResource) apply(ctx context.Context, plan tfsdk.Plan, st *tfsdk.State, diags *diag.Diagnostics) {
	defer r.c.lock("settings")()      // cloudipam_webhook writes the same object
	cur, err := getSettings(ctx, r.c) // the current revision for If-Match
	if err != nil {
		diags.AddError("Read failed", err.Error())
		return
	}
	rev, _ := cur["revision"].(float64)
	body := settingsBody(ctx, plan, diags)
	for name := range body {
		if _, ok := cur[name]; !ok {
			diags.AddAttributeError(path.Root(name), "Setting not supported by the server",
				"This cloudipam does not know "+name+". Update cloudipam, or remove the setting from the configuration.")
		}
	}
	if diags.HasError() {
		return
	}
	obj := cur
	if len(body) > 0 {
		if obj, err = r.c.do(ctx, "PATCH", "/v1/settings", body, int64(rev)); err != nil {
			addError(ctx, diags, "Update failed", err, *st)
			return
		}
	}
	st.Raw = plan.Raw
	setSettings(ctx, obj, plan.GetAttribute, st, diags)
}

func (r *settingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *settingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *settingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	obj, err := getSettings(ctx, r.c)
	if err != nil {
		resp.Diagnostics.AddError("Read failed", err.Error())
		return
	}
	setSettings(ctx, obj, req.State.GetAttribute, &resp.State, &resp.Diagnostics)
}

func (r *settingsResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *settingsResource) ImportState(ctx context.Context, _ resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "settings")...)
}
