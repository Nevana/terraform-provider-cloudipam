package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/identityschema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

type kind int

const (
	kString kind = iota
	kBool
	kLabels
	kInt
)

// field is one attribute that maps 1:1 to a JSON property.
type field struct {
	name     string
	kind     kind
	required bool
	replace  bool // a change forces a new resource
	input    bool // only sent on create, never returned (prefix_length)
	empty    bool // optional; unset means "" or an empty map, so removing it clears the server value
	nullable bool // optional; unset means null, so removing it sends JSON null
}

// spec describes one resource; all five share genericResource.
type spec struct {
	typeName   string
	parent     string // attribute holding the parent id; "" for orgs
	createPath string // %s is the parent id
	itemPath   string // %s is the id
	recursive  bool   // offers recursive_delete
	permission string // what reading it takes; "" for catalog entries, which everyone may read
	idField    string // JSON property that identifies the object; "id" when empty (catalog entries use "slug")
	fields     []field
}

// item is the path of one object, children the collection below a parent ("" for a type without one).
func (s spec) item(id string) string { return fmt.Sprintf(s.itemPath, url.PathEscape(id)) }
func (s spec) children(parent string) string {
	if s.parent == "" {
		return s.createPath
	}
	return fmt.Sprintf(s.createPath, url.PathEscape(parent))
}

// catalogFields are shared by stage and subnet types.
var catalogFields = []field{
	{name: "slug", kind: kString, required: true, replace: true}, {name: "display_name", kind: kString, required: true},
	{name: "description", kind: kString, empty: true}, {name: "sort_order", kind: kInt}, {name: "is_default", kind: kBool},
}

var common = []field{
	{name: "description", kind: kString, empty: true},
	{name: "labels", kind: kLabels, empty: true},
}

var specs = []spec{
	{typeName: "org", permission: "ipam.orgs.get", itemPath: "/v1/orgs/%s", createPath: "/v1/orgs", recursive: true, fields: append([]field{
		{name: "name", kind: kString, required: true}, {name: "display_name", kind: kString, empty: true},
		{name: "hyperscaler", kind: kString, required: true}, {name: "deletion_protection", kind: kBool},
	}, common...)},
	{typeName: "block", permission: "ipam.blocks.get", parent: "org_id", createPath: "/v1/orgs/%s/blocks", itemPath: "/v1/blocks/%s",
		recursive: true, fields: append([]field{
			{name: "name", kind: kString, required: true}, {name: "cidr", kind: kString, required: true},
			{name: "deletion_protection", kind: kBool},
		}, common...)},
	{typeName: "stage", permission: "ipam.stages.get", parent: "block_id", createPath: "/v1/blocks/%s/stages", itemPath: "/v1/stages/%s",
		recursive: true, fields: append([]field{
			{name: "name", kind: kString}, {name: "stage_type", kind: kString, required: true},
			{name: "cidr", kind: kString}, {name: "prefix_length", kind: kInt, replace: true, input: true},
			{name: "deletion_protection", kind: kBool},
		}, common...)},
	{typeName: "subnetwork", permission: "ipam.subnetworks.get", parent: "stage_id", createPath: "/v1/stages/%s/subnetworks", itemPath: "/v1/subnetworks/%s",
		fields: append([]field{
			{name: "name", kind: kString, required: true}, {name: "subnet_type", kind: kString, required: true},
			{name: "cidr", kind: kString}, {name: "prefix_length", kind: kInt, replace: true, input: true},
			{name: "region", kind: kString, nullable: true}, {name: "cloud_ref", kind: kString, nullable: true},
		}, common...)},
	{typeName: "secondary_range", permission: "ipam.secondaryRanges.get", parent: "subnetwork_id", createPath: "/v1/subnetworks/%s/secondary-ranges",
		itemPath: "/v1/secondary-ranges/%s", fields: append([]field{
			{name: "name", kind: kString, required: true}, {name: "kind", kind: kString, required: true},
			{name: "cidr", kind: kString, required: true},
		}, common...)},
	{typeName: "hyperscaler", idField: "slug", itemPath: "/v1/hyperscalers/%s", createPath: "/v1/hyperscalers", fields: []field{
		{name: "slug", kind: kString, required: true, replace: true}, {name: "display_name", kind: kString, required: true},
		{name: "description", kind: kString, empty: true}, {name: "reserved_ips_per_subnet", kind: kInt}, {name: "enabled", kind: kBool},
	}},
	{typeName: "stage_type", idField: "slug", itemPath: "/v1/stage-types/%s", createPath: "/v1/stage-types", fields: catalogFields},
	{typeName: "subnet_type", idField: "slug", itemPath: "/v1/subnet-types/%s", createPath: "/v1/subnet-types", fields: catalogFields},
}

// fieldDocs describes the attributes shared by the five resources.
var fieldDocs = map[string]string{
	"name":                    "Name, unique among its siblings.",
	"display_name":            "Human-readable name.",
	"hyperscaler":             "Cloud provider slug the org allocates for, for example `aws`, `azure` or `gcp`. Must be enabled on the server.",
	"description":             "Free-text description.",
	"labels":                  "Key-value labels.",
	"deletion_protection":     "Refuse deletion while true. Blocks follow the server's `protect_new_blocks` setting by default.",
	"cidr":                    "Address range in CIDR notation, IPv6 in its shortest lower-case form. Set it, or set `prefix_length` to let the server pick a free range. A change is applied in place; the server refuses one that would orphan a child or overlap a sibling.",
	"stage_type":              "Stage type slug, for example `dev` or `prod`. Must exist on the server.",
	"subnet_type":             "Subnet type slug, for example `internal`. Must exist on the server.",
	"region":                  "Cloud region of the subnetwork.",
	"cloud_ref":               "Identifier of the cloud network object that uses this subnetwork.",
	"kind":                    "Kind of secondary range, for example `pods` or `services`.",
	"slug":                    "Identifier used to reference the entry from other resources; changing it replaces the resource.",
	"sort_order":              "Position in lists, 0 to 10000; the server defaults to 100.",
	"is_default":              "Whether the entry is one of the server's defaults.",
	"enabled":                 "Whether the hyperscaler can be selected for new orgs; the server defaults to true.",
	"reserved_ips_per_subnet": "Addresses the cloud reserves in every subnet, 0 to 256.",
}

var typeDocs = map[string]string{
	"hyperscaler":     "A cloud provider that orgs allocate for, with the addresses it reserves per subnet.",
	"stage_type":      "A stage type, for example `prod`, that stages refer to.",
	"subnet_type":     "A subnetwork type, for example `internal`, that subnetworks refer to.",
	"org":             "An organization: the top level that owns blocks.",
	"block":           "An address block of an org.",
	"stage":           "A stage (for example prod) carved out of a block.",
	"subnetwork":      "A subnetwork allocated from a stage.",
	"secondary_range": "A secondary range of a subnetwork (for example pods or services).",
}

type genericResource struct {
	spec spec
	c    *client
	data bool // used by a data source: no timeouts attribute
}

// defaultTimeout bounds a create, update or delete unless the configuration has a timeouts block.
const defaultTimeout = 20 * time.Minute

// withTimeout applies the timeouts block (read from plan or state) to ctx. which is "create", "update" or "delete".
func withTimeout(ctx context.Context, get getFunc, which string) (context.Context, context.CancelFunc, diag.Diagnostics) {
	var t timeouts.Value
	diags := get(ctx, path.Root("timeouts"), &t)
	var d time.Duration
	var dd diag.Diagnostics
	switch which {
	case "create":
		d, dd = t.Create(ctx, defaultTimeout)
	case "update":
		d, dd = t.Update(ctx, defaultTimeout)
	default:
		d, dd = t.Delete(ctx, defaultTimeout)
	}
	diags.Append(dd...)
	ctx, cancel := context.WithTimeout(ctx, d)
	return ctx, cancel, diags
}

func (r *genericResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.spec.typeName
}

func (r *genericResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if c, ok := req.ProviderData.(*client); ok {
		r.c = c
	}
}

func (r *genericResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = r.schema(false)
}

// schemaVersion is 1 for resources with prefix_length, which was a string in version 0.
func (r *genericResource) schemaVersion() int64 {
	for _, f := range r.spec.fields {
		if f.name == "prefix_length" {
			return 1
		}
	}
	return 0
}

// schema builds the schema; legacy gives the version 0 shape (prefix_length as string) for the state upgrader.
func (r *genericResource) schema(legacy bool) schema.Schema {
	attrs := map[string]schema.Attribute{
		"id": schema.StringAttribute{Computed: true, Description: "Identifier assigned by the server (a UUID; the slug for catalog entries); also the import ID.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		"revision": schema.Int64Attribute{
			Computed: true, Description: "Sent as If-Match on update and delete.",
		},
	}
	if r.spec.parent != "" {
		attrs[r.spec.parent] = schema.StringAttribute{Required: true, Validators: []validator.String{uuidCheck}, Description: "ID of the parent (a lower-case UUID); changing it replaces the resource.", PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}}
	}
	if r.spec.recursive {
		attrs["recursive_delete"] = schema.BoolAttribute{Optional: true, Description: "Delete children with the node. Off by default."}
	}
	for _, f := range r.spec.fields {
		switch f.kind {
		case kString:
			a := schema.StringAttribute{Validators: stringValidators(r.spec.typeName, f.name), Description: fieldDocs[f.name], Required: f.required, Optional: !f.required,
				Computed: !f.required && !f.input && !f.nullable}
			if f.empty {
				a.Default = stringdefault.StaticString("")
			}
			if f.replace {
				a.PlanModifiers = append(a.PlanModifiers, stringplanmodifier.RequiresReplace())
			}
			if a.Computed && !f.empty {
				a.PlanModifiers = append(a.PlanModifiers, stringplanmodifier.UseStateForUnknown())
			}
			attrs[f.name] = a
		case kInt:
			if !f.input {
				attrs[f.name] = schema.Int64Attribute{Description: fieldDocs[f.name], Optional: true, Computed: true,
					PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}}
				continue
			}
			if legacy {
				attrs[f.name] = schema.StringAttribute{Optional: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}}
				continue
			}
			attrs[f.name] = schema.Int64Attribute{Validators: []validator.Int64{prefixLengthCheck{}}, Optional: true, Description: "Prefix length to allocate; mutually exclusive with cidr. Not returned by the server. A different length replaces the resource, and so does one that is only known after the apply.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplaceIf(replacePrefix,
					"Replaces the resource when the prefix length differs from the one of the current cidr, or is not known yet.", "")}}
		case kBool:
			attrs[f.name] = schema.BoolAttribute{Description: fieldDocs[f.name], Optional: true, Computed: true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}}
		case kLabels:
			attrs[f.name] = schema.MapAttribute{Validators: []validator.Map{labelsCheck{}}, Description: fieldDocs[f.name], ElementType: types.StringType, Optional: true, Computed: true,
				Default: mapdefault.StaticValue(types.MapValueMust(types.StringType, map[string]attr.Value{}))}
		}
	}
	sch := schema.Schema{Version: r.schemaVersion(), Attributes: attrs, Description: typeDocs[r.spec.typeName]}
	if !legacy {
		sch.Blocks = map[string]schema.Block{"timeouts": timeouts.Block(context.Background(), timeouts.Opts{Create: true, Update: true, Delete: true})}
	}
	return sch
}

// body builds the JSON for create (all known values) or update (changed values only, against state).
func (r *genericResource) body(ctx context.Context, plan, state getFunc) (map[string]any, error) {
	out := map[string]any{}
	for _, f := range r.spec.fields {
		pv, err := readField(ctx, plan, f)
		if err != nil {
			return nil, err
		}
		if pv.IsNull() && f.nullable && state != nil {
			if sv, err := readField(ctx, state, f); err != nil {
				return nil, err
			} else if !sv.IsNull() {
				out[f.name] = nil // removed from the configuration: clear it on the server
			}
			continue
		}
		if pv.IsNull() || pv.IsUnknown() {
			continue
		}
		if state != nil {
			if f.input {
				continue
			}
			sv, err := readField(ctx, state, f)
			if err != nil {
				return nil, err
			}
			if sv.Equal(pv) {
				continue
			}
		}
		switch v := pv.(type) {
		case types.String:
			if f.name == "cidr" { // a value that was unknown while planning has not been validated yet
				if p := cidrCheck.bad(v.ValueString()); p != "" {
					return nil, errors.New(p)
				}
			}
			out[f.name] = v.ValueString()
		case types.Int64:
			out[f.name] = v.ValueInt64()
		case types.Bool:
			out[f.name] = v.ValueBool()
		case types.Map:
			m := map[string]string{}
			for k, e := range v.Elements() {
				m[k] = e.(types.String).ValueString()
			}
			out[f.name] = m
		}
	}
	return out, nil
}

func (r *genericResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	ctx, cancel, d := withTimeout(ctx, req.Plan.GetAttribute, "create")
	defer cancel()
	if resp.Diagnostics.Append(d...); resp.Diagnostics.HasError() {
		return
	}
	body, err := r.body(ctx, req.Plan.GetAttribute, nil)
	if err != nil {
		resp.Diagnostics.AddError("Invalid configuration", err.Error())
		return
	}
	p := r.spec.createPath
	if r.spec.parent != "" {
		var pid types.String
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(r.spec.parent), &pid)...)
		p = r.spec.children(pid.ValueString())
	}
	obj, err := r.c.do(ctx, "POST", p, body, 0)
	if err != nil {
		addCreateError(ctx, &resp.Diagnostics, r.spec.typeName, err, resp.State)
		return
	}
	r.save(ctx, obj, req.Plan.GetAttribute, &resp.State, &resp.Diagnostics)
	setIdentity(ctx, resp.State, resp.Identity, &resp.Diagnostics)
}

func (r *genericResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	obj, err := r.c.do(ctx, "GET", r.spec.item(id.ValueString()), nil, 0)
	if err != nil {
		var parent types.String
		if r.spec.parent != "" {
			resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(r.spec.parent), &parent)...)
		}
		err = r.deleted(ctx, id.ValueString(), parent.ValueString(), err)
	}
	if err == errNotFound {
		setIdentity(ctx, resp.State, resp.Identity, &resp.Diagnostics) // the framework wants one even when the object is gone
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Read failed", err.Error())
		return
	}
	r.save(ctx, obj, req.State.GetAttribute, &resp.State, &resp.Diagnostics)
	setIdentity(ctx, resp.State, resp.Identity, &resp.Diagnostics)
}

func (r *genericResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	ctx, cancel, d := withTimeout(ctx, req.Plan.GetAttribute, "update")
	defer cancel()
	if resp.Diagnostics.Append(d...); resp.Diagnostics.HasError() {
		return
	}
	var id types.String
	var rev types.Int64
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("revision"), &rev)...)
	body, err := r.body(ctx, req.Plan.GetAttribute, req.State.GetAttribute)
	if err != nil {
		resp.Diagnostics.AddError("Invalid configuration", err.Error())
		return
	}
	var obj map[string]any
	if len(body) == 0 { // only recursive_delete changed
		obj, err = r.c.do(ctx, "GET", r.spec.item(id.ValueString()), nil, 0)
	} else {
		obj, err = r.c.do(ctx, "PATCH", r.spec.item(id.ValueString()), body, rev.ValueInt64())
	}
	if err != nil {
		addError(ctx, &resp.Diagnostics, "Update failed", err, resp.State)
		return
	}
	r.save(ctx, obj, req.Plan.GetAttribute, &resp.State, &resp.Diagnostics)
	setIdentity(ctx, resp.State, resp.Identity, &resp.Diagnostics)
}

func (r *genericResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	ctx, cancel, d := withTimeout(ctx, req.State.GetAttribute, "delete")
	defer cancel()
	if resp.Diagnostics.Append(d...); resp.Diagnostics.HasError() {
		return
	}
	var id types.String
	var rev types.Int64
	var rec types.Bool
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("revision"), &rev)...)
	p := r.spec.item(id.ValueString())
	if r.spec.recursive {
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("recursive_delete"), &rec)...)
		if rec.ValueBool() {
			p += "?recursive=true"
		}
	}
	if _, err := r.c.do(ctx, "DELETE", p, nil, rev.ValueInt64()); err != nil {
		var parent types.String
		if r.spec.parent != "" {
			resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(r.spec.parent), &parent)...)
		}
		if err = r.deleted(ctx, id.ValueString(), parent.ValueString(), err); err != errNotFound {
			addError(ctx, &resp.Diagnostics, "Delete failed", err, resp.State)
		}
	}
}

// deleted turns a 403 into errNotFound when the object is certain to be gone. To everyone but super admins the server
// answers 403 for a missing object, as it does for one the token may not read. Roles are inherited, so a token that may
// read this type of object on the parent may read each of its children, and a 403 then means that there is none.
func (r *genericResource) deleted(ctx context.Context, id, parent string, err error) error {
	if err == errNotFound {
		r.c.gone.Store(id, true)
	}
	if !hasStatus(err, http.StatusForbidden) || r.spec.permission == "" {
		return err
	}
	_, gone := r.c.gone.Load(parent) // deleted with its parent, which is read first
	if !gone {
		resource := map[string]any{"kind": "root"}
		if r.spec.parent != "" {
			resource = map[string]any{"kind": parentType[r.spec.parent], "id": parent}
		}
		res, e := r.c.do(ctx, "POST", "/v1/iam/test-permissions", map[string]any{"resource": resource, "permissions": []string{r.spec.permission}}, 0)
		if e != nil {
			return err
		}
		gone = slices.Contains(jsonStrings(res["permissions"]), r.spec.permission)
	}
	if !gone {
		return fmt.Errorf("%w\nEither the object was deleted, or the token lost its access to it. "+
			"If it was deleted, remove it from the state with `tofu state rm`", err)
	}
	r.c.gone.Store(id, true)
	return errNotFound
}

// parentType maps a parent attribute to the spec type it points at.
var parentType = map[string]string{"org_id": "org", "block_id": "block", "stage_id": "stage", "subnetwork_id": "subnetwork"}

// resolvePath turns "org/block/stage/subnetwork" (as deep as the resource is) into the id of the last object.
func (r *genericResource) resolvePath(ctx context.Context, p string) (string, error) {
	var chain []spec // from the resource up to the org
	for s, ok := r.spec, true; ok; {
		chain = append([]spec{s}, chain...)
		var t string
		if t, ok = parentType[s.parent]; ok {
			for _, c := range specs {
				if c.typeName == t {
					s = c
				}
			}
		}
	}
	names := strings.Split(p, "/")
	if len(names) != len(chain) {
		return "", fmt.Errorf("a %s is imported as %q: %d names separated by /, got %d", r.spec.typeName, pathExample(chain), len(chain), len(names))
	}
	id := ""
	for i, s := range chain {
		obj, err := findByKey(ctx, r.c, s, id, names[i])
		if err != nil {
			return "", err
		}
		id, _ = obj["id"].(string)
	}
	return id, nil
}

func pathExample(chain []spec) string {
	var t []string
	for _, s := range chain {
		t = append(t, s.typeName+"-name")
	}
	return strings.Join(t, "/")
}

// ImportState takes the id, a name path such as acme/main/prod/app (not for catalog entries, whose id is the slug),
// or a resource identity.
func (r *genericResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := req.ID
	if id == "" && req.Identity != nil {
		resp.Diagnostics.Append(req.Identity.GetAttribute(ctx, path.Root("id"), &id)...)
	}
	fail := func(problem string) { resp.Diagnostics.AddError("Import failed", problem) }
	switch isID := uuidRE.MatchString(strings.ToLower(id)); {
	case r.spec.idField != "":
		if p := slugCheck.bad(id); p != "" {
			fail(p)
			return
		}
	case isID:
		id = strings.ToLower(id) // as the server writes it
	case r.spec.parent != "" && !strings.Contains(id, "/"):
		fail(fmt.Sprintf("%q is neither an id (a UUID) nor a name path.", id))
		return
	default:
		var err error
		if id, err = r.resolvePath(ctx, id); err != nil {
			fail(err.Error())
			return
		}
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
	if resp.Identity != nil {
		resp.Diagnostics.Append(resp.Identity.SetAttribute(ctx, path.Root("id"), id)...)
	}
}

// IdentitySchema makes the id the resource identity (Terraform 1.12 and newer).
func (r *genericResource) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = identityschema.Schema{Attributes: map[string]identityschema.Attribute{
		"id": identityschema.StringAttribute{RequiredForImport: true},
	}}
}

// setIdentity copies the id from state to the identity, when Terraform supports identities.
func setIdentity(ctx context.Context, st tfsdk.State, ident *tfsdk.ResourceIdentity, diags *diag.Diagnostics) {
	if ident == nil {
		return
	}
	var id types.String
	diags.Append(st.GetAttribute(ctx, path.Root("id"), &id)...)
	diags.Append(ident.SetAttribute(ctx, path.Root("id"), id)...)
}

// UpgradeState converts prefix_length from the version 0 string to a number.
func (r *genericResource) UpgradeState(_ context.Context) map[int64]resource.StateUpgrader {
	if r.schemaVersion() == 0 {
		return nil
	}
	prior := r.schema(true)
	return map[int64]resource.StateUpgrader{0: {PriorSchema: &prior, StateUpgrader: func(_ context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
		var m map[string]tftypes.Value
		if err := req.State.Raw.As(&m); err != nil {
			resp.Diagnostics.AddError("Upgrade failed", err.Error())
			return
		}
		n := tftypes.NewValue(tftypes.Number, nil)
		var s string
		if m["prefix_length"].IsKnown() && !m["prefix_length"].IsNull() {
			if err := m["prefix_length"].As(&s); err != nil {
				resp.Diagnostics.AddError("Upgrade failed", err.Error())
				return
			}
			v, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				resp.Diagnostics.AddError("Upgrade failed", "prefix_length must be a number: "+err.Error())
				return
			}
			n = tftypes.NewValue(tftypes.Number, v)
		}
		m["prefix_length"] = n
		for name, typ := range resp.State.Raw.Type().(tftypes.Object).AttributeTypes {
			if _, ok := m[name]; !ok { // attributes added since version 0, such as timeouts
				m[name] = tftypes.NewValue(typ, nil)
			}
		}
		resp.State.Raw = tftypes.NewValue(resp.State.Raw.Type(), m)
	}}}
}

// replacePrefix skips the replacement when prefix_length matches the stored cidr: the server never returns
// prefix_length, so it is null after an import, and switching to an equal cidr changes nothing.
func replacePrefix(ctx context.Context, req planmodifier.Int64Request, resp *int64planmodifier.RequiresReplaceIfFuncResponse) {
	if req.State.Raw.IsNull() || req.PlanValue.IsNull() {
		return
	}
	if req.PlanValue.IsUnknown() { // it may turn out different: plan the replacement instead of surprising the apply
		resp.RequiresReplace = true
		return
	}
	var cidr types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("cidr"), &cidr)...)
	p, err := netip.ParsePrefix(cidr.ValueString())
	resp.RequiresReplace = err != nil || int64(p.Bits()) != req.PlanValue.ValueInt64()
}
