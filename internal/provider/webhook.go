package provider

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// ── cloudipam_webhook ───────────────────────────────────────────────────────

// webhookResource is one entry of the list webhooks in /v1/settings. The API only replaces the whole list, so every
// change reads it, edits one entry and writes it back with If-Match.
type webhookResource struct{ iamBase }

type webhookModel struct {
	ID         types.String `tfsdk:"id"`
	Name       types.String `tfsdk:"name"`
	Kind       types.String `tfsdk:"kind"`
	URLEnv     types.String `tfsdk:"url_env"`
	SecretEnv  types.String `tfsdk:"secret_env"`
	Recipients types.Set    `tfsdk:"recipients"`
	Digest     types.Bool   `tfsdk:"digest"`
	Events     types.Set    `tfsdk:"events"`
	Enabled    types.Bool   `tfsdk:"enabled"`
}

var (
	webhookName = matches(regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`), "a lower-case name of a-z, 0-9, _ and -, at most 63 characters", 63)
	webhookKind = matches(regexp.MustCompile(`^(slack|teams|json|email)$`), "slack, teams, json or email", 16)
	webhookEnv  = matches(regexp.MustCompile(`^IPAM_WEBHOOK_[A-Z0-9_]{1,115}$`), "the name of a server variable that starts with IPAM_WEBHOOK_", 128)
)

func (r *webhookResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_webhook"
}

func (r *webhookResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	none := setdefault.StaticValue(types.SetValueMust(types.StringType, nil))
	resp.Schema = schema.Schema{Description: "A target for alerts and changes: a Slack or Teams channel, a signed JSON webhook, or email. Targets that are not " +
		"managed here stay unchanged. URL and secret stay on the server: the resource only names the variables that hold them. Needs a super admin token.",
		Attributes: map[string]schema.Attribute{
			"id":         schema.StringAttribute{Computed: true, PlanModifiers: idPlan, Description: "The name; also the import ID."},
			"name":       schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{webhookName}, Description: "Unique name. Changing it replaces the target."},
			"kind":       schema.StringAttribute{Required: true, Validators: []validator.String{webhookKind}, Description: "`slack`, `teams`, `json` or `email`. `email` needs cloudipam 0.1.0-alpha.5 or newer and a mail server."},
			"url_env":    schema.StringAttribute{Optional: true, Validators: []validator.String{webhookEnv}, Description: "Name of the server variable that holds the target URL (`IPAM_WEBHOOK_...`). Required for every kind but `email`."},
			"secret_env": schema.StringAttribute{Optional: true, Validators: []validator.String{webhookEnv}, Description: "Name of the server variable that holds the signing secret (`IPAM_WEBHOOK_...`). Required for `json`."},
			"recipients": schema.SetAttribute{Optional: true, Computed: true, Default: none, ElementType: types.StringType, Validators: []validator.Set{eachString{emailCheck}},
				Description: "Email addresses, 1 to 50; required for `email` and only allowed there."},
			"digest": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				Description: "Send one mail for everything new instead of one per event. Only for `email`. Needs cloudipam 0.1.0-alpha.6 or newer."},
			"events": schema.SetAttribute{Optional: true, Computed: true, Default: none, ElementType: types.StringType, Description: "Events to send: `alert.firing`, `alert.resolved`, `alert.silenced`, " +
				"`alert.unsilenced`, `overlap.detected`, `node.created` and `node.deleted`. Empty sends all."},
			"enabled": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), Description: "Whether events are sent."},
		}}
}

// ValidateConfig reports what the kind needs while planning.
func (r *webhookResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m webhookModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.Kind.IsNull() || m.Kind.IsUnknown() {
		return
	}
	fail := func(name, problem string) {
		resp.Diagnostics.AddAttributeError(path.Root(name), "Invalid target", problem+" for the kind "+m.Kind.ValueString()+".")
	}
	none := !m.Recipients.IsUnknown() && len(m.Recipients.Elements()) == 0
	if m.Kind.ValueString() == "email" {
		if none {
			fail("recipients", "recipients is required")
		}
		if !m.URLEnv.IsNull() {
			fail("url_env", "url_env is not allowed")
		}
		if !m.SecretEnv.IsNull() {
			fail("secret_env", "secret_env is not allowed")
		}
		return
	}
	if m.Digest.ValueBool() {
		fail("digest", "digest is not allowed")
	}
	if m.URLEnv.IsNull() {
		fail("url_env", "url_env is required")
	}
	if m.Kind.ValueString() == "json" && m.SecretEnv.IsNull() {
		fail("secret_env", "secret_env is required")
	}
	if !none && !m.Recipients.IsUnknown() {
		fail("recipients", "recipients is not allowed")
	}
}

func (m *webhookModel) fill(obj map[string]any) {
	m.ID, m.Name, m.Kind, m.URLEnv, m.SecretEnv = str(obj, "name"), str(obj, "name"), str(obj, "kind"), str(obj, "url_env"), str(obj, "secret_env")
	if m.URLEnv.ValueString() == "" {
		m.URLEnv = types.StringNull() // email
	}
	m.Recipients, m.Events = strings2set(jsonStrings(obj["recipients"])), strings2set(jsonStrings(obj["events"]))
	on, _ := obj["enabled"].(bool)
	digest, _ := obj["digest"].(bool)
	m.Enabled, m.Digest = types.BoolValue(on), types.BoolValue(digest)
}

func (m *webhookModel) body(ctx context.Context, diags *diag.Diagnostics) map[string]any {
	b := map[string]any{"name": m.Name.ValueString(), "kind": m.Kind.ValueString(), "url_env": m.URLEnv.ValueString(),
		"events": set2strings(ctx, m.Events, diags), "enabled": m.Enabled.ValueBool()}
	if !m.SecretEnv.IsNull() {
		b["secret_env"] = m.SecretEnv.ValueString()
	}
	if rcpt := set2strings(ctx, m.Recipients, diags); len(rcpt) > 0 { // servers before 0.1.0-alpha.5 do not know the field
		b["recipients"] = rcpt
	}
	if m.Digest.ValueBool() { // left out when false: servers before 0.1.0-alpha.6 do not know the field
		b["digest"] = true
	}
	return b
}

func webhookIndex(hooks []map[string]any, name string) int {
	return slices.IndexFunc(hooks, func(h map[string]any) bool { return h["name"] == name })
}

// change edits the list of targets under the settings lock and returns the entry called name afterwards.
func (r *webhookResource) change(ctx context.Context, name string, edit func(hooks []map[string]any, i int) ([]map[string]any, error)) (map[string]any, error) {
	unlock := r.c.lock("settings")
	defer unlock()
	for try := 1; ; try++ {
		cur, err := getSettings(ctx, r.c)
		if err != nil {
			return nil, err
		}
		if slices.Contains(jsonStrings(cur["managed_fields"]), "webhooks") {
			return nil, errors.New("the deployment sets the webhooks of this server (IPAM_MANAGED_SETTINGS), so they cannot be changed here")
		}
		hooks := objects(cur["webhooks"])
		for _, h := range hooks {
			delete(h, "status") // read-only
		}
		if hooks, err = edit(hooks, webhookIndex(hooks, name)); err != nil {
			return nil, err
		}
		rev, _ := cur["revision"].(float64)
		obj, err := r.c.do(ctx, "PATCH", "/v1/settings", map[string]any{"webhooks": hooks}, int64(rev))
		if errors.Is(err, errStale) && try < maxPolicyTries {
			continue
		}
		if err != nil {
			return nil, err
		}
		hooks = objects(obj["webhooks"])
		if i := webhookIndex(hooks, name); i >= 0 {
			return hooks[i], nil
		}
		return nil, nil
	}
}

func (r *webhookResource) write(ctx context.Context, create bool, plan tfsdk.Plan, st *tfsdk.State, diags *diag.Diagnostics) {
	var m webhookModel
	diags.Append(plan.Get(ctx, &m)...)
	body := m.body(ctx, diags)
	if diags.HasError() {
		return
	}
	obj, err := r.change(ctx, m.Name.ValueString(), func(hooks []map[string]any, i int) ([]map[string]any, error) {
		switch {
		case i < 0:
			return append(hooks, body), nil
		case create:
			return nil, fmt.Errorf("a target named %q exists already; import it with `tofu import cloudipam_webhook.<name> %s`", m.Name.ValueString(), m.Name.ValueString())
		}
		if hooks[i]["kind"] == body["kind"] { // keep what this provider does not know
			for k, v := range hooks[i] {
				if _, ok := body[k]; !ok && k != "secret_env" && k != "recipients" && k != "digest" {
					body[k] = v
				}
			}
		}
		hooks[i] = body
		return hooks, nil
	})
	if err != nil {
		addError(ctx, diags, map[bool]string{true: "Create failed", false: "Update failed"}[create], err, *st)
		return
	}
	m.fill(obj)
	diags.Append(st.Set(ctx, &m)...)
}

func (r *webhookResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.write(ctx, true, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *webhookResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.write(ctx, false, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *webhookResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m webhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	cur, err := getSettings(ctx, r.c)
	if err != nil {
		resp.Diagnostics.AddError("Read failed", err.Error())
		return
	}
	hooks := objects(cur["webhooks"])
	i := webhookIndex(hooks, m.ID.ValueString())
	if i < 0 {
		resp.State.RemoveResource(ctx)
		return
	}
	m.fill(hooks[i])
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *webhookResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m webhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.change(ctx, m.ID.ValueString(), func(hooks []map[string]any, i int) ([]map[string]any, error) {
		if i < 0 {
			return nil, errNotFound
		}
		return slices.Delete(hooks, i, i+1), nil
	})
	if err != nil && err != errNotFound {
		addError(ctx, &resp.Diagnostics, "Delete failed", err, resp.State)
	}
}

func (r *webhookResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if p := webhookName.bad(req.ID); p != "" {
		resp.Diagnostics.AddError("Import failed", p)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
