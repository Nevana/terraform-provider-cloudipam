package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// ephemeralToken is a service account token for one run (OpenTofu 1.11, Terraform 1.10): created when it is opened and
// revoked when it is closed, so its secret is in neither the state nor the plan.
type ephemeralToken struct{ c *client }

type ephemeralTokenModel struct {
	ID               types.String `tfsdk:"id"`
	ServiceAccountID types.String `tfsdk:"service_account_id"`
	Name             types.String `tfsdk:"name"`
	Token            types.String `tfsdk:"token"`
	ExpiresAt        types.String `tfsdk:"expires_at"`
}

// openToken is what Close needs to revoke the token.
type openToken struct{ ServiceAccount, ID, Name string }

const openTokenKey = "token"

var tokenNameCheck = matches(regexp.MustCompile(`\S`), "a token name of 1 to 128 characters", 128)

func (e *ephemeralToken) Metadata(_ context.Context, req ephemeral.MetadataRequest, resp *ephemeral.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service_account_token"
}

func (e *ephemeralToken) Configure(_ context.Context, req ephemeral.ConfigureRequest, _ *ephemeral.ConfigureResponse) {
	if c, ok := req.ProviderData.(*client); ok {
		e.c = c
	}
}

func (e *ephemeralToken) Schema(_ context.Context, _ ephemeral.SchemaRequest, resp *ephemeral.SchemaResponse) {
	resp.Schema = schema.Schema{Description: "An API token of a service account for one run. It is created when the run needs it, revoked at the end, and never " +
		"stored in the state or the plan. Needs OpenTofu 1.11 or Terraform 1.10, and a super admin token.", Attributes: map[string]schema.Attribute{
		"id":                 schema.StringAttribute{Computed: true, Description: "Token id."},
		"service_account_id": schema.StringAttribute{Required: true, Validators: []validator.String{uuidCheck}, Description: "ID of the service account that owns the token."},
		"name":               schema.StringAttribute{Optional: true, Computed: true, Validators: []validator.String{tokenNameCheck}, Description: "Token name, at most 128 characters; default `ephemeral`."},
		"token":              schema.StringAttribute{Computed: true, Sensitive: true, Description: "The token secret (`ipam_t_…`)."},
		"expires_at":         schema.StringAttribute{Computed: true, Description: "When the token expires if it cannot be revoked: after one day."},
	}}
}

func (e *ephemeralToken) Open(ctx context.Context, req ephemeral.OpenRequest, resp *ephemeral.OpenResponse) {
	var m ephemeralTokenModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if m.Name.IsNull() {
		m.Name = types.StringValue("ephemeral")
	}
	obj, err := e.c.do(ctx, "POST", tokensPath(m.ServiceAccountID.ValueString()), map[string]any{"name": m.Name.ValueString(), "expires_in_days": 1}, 0)
	if err != nil {
		addError(ctx, &resp.Diagnostics, "Cannot create the token", err, tfsdk.State{})
		return
	}
	m.ID, m.Token, m.ExpiresAt = str(obj, "id"), str(obj, "token"), str(obj, "expires_at")
	private, err := json.Marshal(openToken{m.ServiceAccountID.ValueString(), m.ID.ValueString(), m.Name.ValueString()})
	if err != nil {
		resp.Diagnostics.AddError("Cannot remember the token", err.Error())
	}
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, openTokenKey, private)...)
	resp.Diagnostics.Append(resp.Result.Set(ctx, &m)...)
}

// Close revokes the token, also when the run was interrupted. A failure is a warning: the run itself is done.
func (e *ephemeralToken) Close(ctx context.Context, req ephemeral.CloseRequest, resp *ephemeral.CloseResponse) {
	private, diags := req.Private.GetKey(ctx, openTokenKey)
	resp.Diagnostics.Append(diags...)
	var t openToken
	if err := json.Unmarshal(private, &t); err != nil {
		resp.Diagnostics.AddWarning("The token was not revoked", "Its id is unknown. It expires one day after it was created.")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	if _, err := e.c.do(ctx, "DELETE", tokensPath(t.ServiceAccount)+"/"+url.PathEscape(t.ID), nil, 0); err != nil && err != errNotFound {
		resp.Diagnostics.AddWarning("The token was not revoked", fmt.Sprintf("Token %q (%s) of the service account %s still works and expires one day after "+
			"it was created. Revoke it in the web UI.\n%s", t.Name, t.ID, t.ServiceAccount, err))
	}
}

func tokensPath(serviceAccount string) string {
	return "/v1/iam/service-accounts/" + url.PathEscape(serviceAccount) + "/tokens"
}
