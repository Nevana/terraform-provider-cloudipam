package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// ── cloudipam_iam_member ────────────────────────────────────────────────────

// iamMemberResource is one role of one member on one node. The API only replaces the whole policy of a node, so every
// change reads the policy, edits one member and writes it back with the etag.
type iamMemberResource struct{ iamBase }

type iamMemberModel struct {
	ID           types.String `tfsdk:"id"`
	ResourceKind types.String `tfsdk:"resource_kind"`
	ResourceID   types.String `tfsdk:"resource_id"`
	Role         types.String `tfsdk:"role"`
	MemberType   types.String `tfsdk:"member_type"`
	MemberID     types.String `tfsdk:"member_id"`
}

var (
	resourceKindCheck = matches(regexp.MustCompile(`^(root|org|block|stage|subnetwork)$`), "root, org, block, stage or subnetwork", 16)
	memberTypeCheck   = matches(regexp.MustCompile(`^(user|serviceAccount|group)$`), "user, serviceAccount or group", 16)
	roleIDCheck       = matches(regexp.MustCompile(`^roles/[a-z0-9][A-Za-z0-9.-]*$`), "a role id such as roles/ipam.viewer or roles/custom.reader", 128)
)

func (r *iamMemberResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_iam_member"
}

func (r *iamMemberResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attr := func(desc string, checks ...validator.String) schema.StringAttribute {
		return schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: checks, Description: desc}
	}
	node := attr("ID of the node; leave it out for `root`.", uuidCheck)
	node.Required, node.Optional = false, true
	resp.Schema = schema.Schema{Description: "Grants one role to one member on one node, and leaves all other bindings of the node alone. " +
		"The role applies to everything below the node too. Every argument forces a new grant. Needs `ipam.iam.getPolicy` and `ipam.iam.setPolicy` on the node.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: idPlan,
				Description: "`<resource_kind>/<resource_id>/<role>/<member_type>/<member_id>`, without `<resource_id>` for `root`; also the import ID."},
			"resource_kind": attr("`root`, `org`, `block`, `stage` or `subnetwork`.", resourceKindCheck),
			"resource_id":   node,
			"role":          attr("Role id, for example `roles/ipam.allocator` or the `id` of a `cloudipam_role`.", roleIDCheck),
			"member_type":   attr("`user`, `serviceAccount` or `group`.", memberTypeCheck),
			"member_id":     attr("ID of the user, service account or group.", uuidCheck),
		}}
}

func (r *iamMemberResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m iamMemberModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if m.ResourceKind.IsUnknown() || m.ResourceKind.IsNull() || m.ResourceID.IsUnknown() {
		return
	}
	if root := m.ResourceKind.ValueString() == "root"; root != m.ResourceID.IsNull() {
		problem := "resource_id is required for the kind " + m.ResourceKind.ValueString() + "."
		if root {
			problem = "The root has no id; leave resource_id out."
		}
		resp.Diagnostics.AddAttributeError(path.Root("resource_id"), "Invalid node", problem)
	}
}

func (m *iamMemberModel) setID() {
	parts := []string{m.ResourceKind.ValueString(), m.ResourceID.ValueString(), m.Role.ValueString(), m.MemberType.ValueString(), m.MemberID.ValueString()}
	if m.ResourceID.IsNull() {
		parts = slices.Delete(parts, 1, 2)
	}
	m.ID = types.StringValue(strings.Join(parts, "/"))
}

// binding is one role of a policy with its members.
type binding struct {
	Role    string   `json:"role"`
	Members []member `json:"members"`
}

type member struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// policy reads the direct bindings of the node and their etag.
func (r *iamMemberResource) policy(ctx context.Context, m iamMemberModel) (bindings []binding, etag string, err error) {
	q := url.Values{"resource_kind": {m.ResourceKind.ValueString()}}
	if !m.ResourceID.IsNull() {
		q.Set("resource_id", m.ResourceID.ValueString())
	}
	obj, err := r.c.do(ctx, "GET", "/v1/iam/policy?"+q.Encode(), nil, 0)
	if err != nil {
		if _, gone := r.c.gone.Load(m.ResourceID.ValueString()); gone && hasStatus(err, http.StatusForbidden) {
			err = errNotFound // the node was deleted; its bindings went with it
		}
		return nil, "", err
	}
	for _, b := range objects(obj["bindings"]) {
		nb := binding{Role: str(b, "role").ValueString()}
		for _, x := range objects(b["members"]) {
			nb.Members = append(nb.Members, member{Type: str(x, "type").ValueString(), ID: str(x, "id").ValueString()})
		}
		bindings = append(bindings, nb)
	}
	if etag = str(obj, "etag").ValueString(); etag == "" { // without one the server would overwrite unconditionally
		return nil, "", errors.New("the server sent a policy without an etag")
	}
	return bindings, etag, nil
}

// maxPolicyTries bounds the repetitions after a 412. Within the provider a lock keeps writers apart, so only changes
// made elsewhere at the same moment cause one.
const maxPolicyTries = 10

// change adds or removes the member and reports whether anything had to be written.
func (r *iamMemberResource) change(ctx context.Context, m iamMemberModel, add bool) error {
	unlock := r.c.lock("policy/" + m.ResourceKind.ValueString() + "/" + m.ResourceID.ValueString())
	defer unlock()
	who := member{Type: m.MemberType.ValueString(), ID: m.MemberID.ValueString()}
	for try := 1; ; try++ {
		bindings, etag, err := r.policy(ctx, m)
		if err != nil {
			return err
		}
		if hasMember(bindings, m.Role.ValueString(), who) == add {
			return nil
		}
		if add {
			bindings = append(bindings, binding{Role: m.Role.ValueString(), Members: []member{who}})
		}
		merged := []binding{} // one entry per role, none without members
		for _, b := range bindings {
			if !add && b.Role == m.Role.ValueString() {
				b.Members = slices.DeleteFunc(b.Members, func(x member) bool { return x == who })
			}
			i := slices.IndexFunc(merged, func(x binding) bool { return x.Role == b.Role })
			switch {
			case len(b.Members) == 0:
			case i < 0:
				merged = append(merged, b)
			default:
				merged[i].Members = append(merged[i].Members, b.Members...)
			}
		}
		node := map[string]any{"kind": m.ResourceKind.ValueString()}
		if !m.ResourceID.IsNull() {
			node["id"] = m.ResourceID.ValueString()
		}
		_, err = r.c.do(ctx, "PUT", "/v1/iam/policy", map[string]any{"resource": node, "etag": etag, "bindings": merged}, 0)
		if !errors.Is(err, errStale) || try == maxPolicyTries {
			return err
		}
	}
}

func hasMember(bindings []binding, role string, who member) bool {
	return slices.ContainsFunc(bindings, func(b binding) bool { return b.Role == role && slices.Contains(b.Members, who) })
}

func (r *iamMemberResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m iamMemberModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.change(ctx, m, true); err != nil {
		if err == errNotFound {
			err = fmt.Errorf("there is no %s with the id %s", m.ResourceKind.ValueString(), m.ResourceID.ValueString())
		}
		addError(ctx, &resp.Diagnostics, "Create failed", err, resp.State)
		return
	}
	m.setID()
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *iamMemberResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m iamMemberModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	bindings, _, err := r.policy(ctx, m)
	if err != nil && err != errNotFound {
		resp.Diagnostics.AddError("Read failed", err.Error())
		return
	}
	if err == errNotFound || !hasMember(bindings, m.Role.ValueString(), member{Type: m.MemberType.ValueString(), ID: m.MemberID.ValueString()}) {
		resp.State.RemoveResource(ctx)
	}
}

func (r *iamMemberResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Update not supported", "Every argument forces a new grant; this is a provider bug.")
}

func (r *iamMemberResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m iamMemberModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.change(ctx, m, false); err != nil && err != errNotFound {
		addError(ctx, &resp.Diagnostics, "Delete failed", err, resp.State)
	}
}

// ImportState takes the id, for example stage/<id>/roles/ipam.allocator/serviceAccount/<id> or
// root/roles/ipam.viewer/group/<id>.
func (r *iamMemberResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	if parts[0] == "root" {
		parts = slices.Insert(parts, 1, "")
	}
	if len(parts) != 6 {
		resp.Diagnostics.AddError("Import failed", `Use "<resource_kind>/<resource_id>/<role>/<member_type>/<member_id>", without "<resource_id>/" for the root.`)
		return
	}
	m := iamMemberModel{ResourceKind: types.StringValue(parts[0]), ResourceID: types.StringValue(parts[1]), Role: types.StringValue(parts[2] + "/" + parts[3]),
		MemberType: types.StringValue(parts[4]), MemberID: types.StringValue(parts[5])}
	checks := []string{resourceKindCheck.bad(parts[0]), roleIDCheck.bad(m.Role.ValueString()), memberTypeCheck.bad(parts[4]), uuidCheck.bad(parts[5])}
	if parts[0] == "root" {
		m.ResourceID = types.StringNull()
	} else {
		checks = append(checks, uuidCheck.bad(parts[1]))
	}
	for _, problem := range checks {
		if problem != "" {
			resp.Diagnostics.AddError("Import failed", problem)
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}
	m.setID()
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// objects returns the JSON objects of a JSON list.
func objects(v any) []map[string]any {
	l, _ := v.([]any)
	out := make([]map[string]any, 0, len(l))
	for _, e := range l {
		if o, ok := e.(map[string]any); ok {
			out = append(out, o)
		}
	}
	return out
}
