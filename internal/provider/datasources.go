package provider

import (
	"context"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type dsBase struct{ c *client }

func (d *dsBase) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	if c, ok := req.ProviderData.(*client); ok {
		d.c = c
	}
}

// nextAvailable suggests free prefixes in a block (for stages) or a stage (for subnetworks).
type nextAvailable struct{ dsBase }

type nextModel struct {
	BlockID        types.String   `tfsdk:"block_id"`
	StageID        types.String   `tfsdk:"stage_id"`
	PrefixLength   types.Int64    `tfsdk:"prefix_length"`
	CandidateCount types.Int64    `tfsdk:"candidate_count"`
	Candidates     []types.String `tfsdk:"candidates"`
	CIDR           types.String   `tfsdk:"cidr"`
}

func (d *nextAvailable) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_next_available"
}

func (d *nextAvailable) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{Description: "Free prefixes, lowest address first. Set block_id or stage_id. " +
		"The result changes as soon as a prefix is taken: do not feed a resource's cidr from it (the next plan would move the resource). " +
		"Allocate with the resource's prefix_length instead; use this data source only to preview free space.", Attributes: map[string]schema.Attribute{
		"block_id":        schema.StringAttribute{Optional: true, Description: "Block to search; set this or `stage_id`."},
		"stage_id":        schema.StringAttribute{Optional: true, Description: "Stage to search; set this or `block_id`."},
		"prefix_length":   schema.Int64Attribute{Required: true, Description: "Prefix length of the free ranges to find."},
		"candidate_count": schema.Int64Attribute{Optional: true, Description: "Number of candidates, default 1."},
		"candidates":      schema.ListAttribute{Computed: true, ElementType: types.StringType, Description: "Free ranges in CIDR notation, lowest address first."},
		"cidr":            schema.StringAttribute{Computed: true, Description: "The first candidate."},
	}}
}

func (d *nextAvailable) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m nextModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var p string
	switch {
	case m.BlockID.ValueString() != "" && m.StageID.ValueString() == "":
		p = "/v1/blocks/" + url.PathEscape(m.BlockID.ValueString())
	case m.StageID.ValueString() != "" && m.BlockID.ValueString() == "":
		p = "/v1/stages/" + url.PathEscape(m.StageID.ValueString())
	default:
		resp.Diagnostics.AddError("Invalid configuration", "Set exactly one of block_id and stage_id.")
		return
	}
	n := int64(1)
	if !m.CandidateCount.IsNull() {
		n = m.CandidateCount.ValueInt64()
	}
	obj, err := d.c.do(ctx, "GET", fmt.Sprintf("%s/next-available?prefix_length=%d&count=%d", p, m.PrefixLength.ValueInt64(), n), nil, 0)
	if err != nil {
		resp.Diagnostics.AddError("Lookup failed", err.Error())
		return
	}
	m.Candidates = nil
	cands, _ := obj["candidates"].([]any)
	for _, c := range cands {
		m.Candidates = append(m.Candidates, types.StringValue(fmt.Sprint(c)))
	}
	m.CIDR = types.StringNull()
	if len(m.Candidates) > 0 {
		m.CIDR = m.Candidates[0]
	} else {
		resp.Diagnostics.AddError("No free prefix", fmt.Sprintf("No free /%d is available.", m.PrefixLength.ValueInt64()))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// lookup finds where an address or prefix lives.
type lookup struct{ dsBase }

var matchType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"kind": types.StringType, "id": types.StringType, "name": types.StringType, "cidr": types.StringType,
}}

func (d *lookup) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_lookup"
}

func (d *lookup) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{Description: "Finds the deepest node that holds an address or CIDR.", Attributes: map[string]schema.Attribute{
		"q":       schema.StringAttribute{Required: true, Description: "IP address or CIDR to look up."},
		"matches": schema.ListAttribute{Computed: true, ElementType: matchType, Description: "Deepest node per match, with `kind`, `id`, `name` and `cidr`."},
	}}
}

func (d *lookup) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var q types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("q"), &q)...)
	obj, err := d.c.do(ctx, "GET", "/v1/lookup?q="+url.QueryEscape(q.ValueString()), nil, 0)
	if err != nil {
		resp.Diagnostics.AddError("Lookup failed", err.Error())
		return
	}
	var out []attr.Value
	ms, _ := obj["matches"].([]any)
	for _, m := range ms {
		p, _ := m.(map[string]any)["path"].([]any)
		if len(p) == 0 {
			continue
		}
		n, _ := p[len(p)-1].(map[string]any)
		str := func(k string) attr.Value {
			if s, ok := n[k].(string); ok {
				return types.StringValue(s)
			}
			return types.StringNull()
		}
		ov, diags := types.ObjectValue(matchType.AttrTypes, map[string]attr.Value{
			"kind": str("kind"), "id": str("id"), "name": str("name"), "cidr": str("cidr"),
		})
		resp.Diagnostics.Append(diags...)
		out = append(out, ov)
	}
	lv, diags := types.ListValue(matchType, out)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("q"), q)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("matches"), lv)...)
}
