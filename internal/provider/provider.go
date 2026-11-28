// Package provider implements the cloudipam Terraform and OpenTofu provider.
package provider

import (
	"context"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type ipamProvider struct{ version string }

// New returns the provider factory.
func New(version string) func() provider.Provider {
	return func() provider.Provider { return &ipamProvider{version: version} }
}

func (p *ipamProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "cloudipam"
	resp.Version = p.version
}

func (p *ipamProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{Attributes: map[string]schema.Attribute{
		"url":   schema.StringAttribute{Optional: true, Description: "Base URL of cloud-ipam. Or CLOUD_IPAM_URL."},
		"token": schema.StringAttribute{Optional: true, Sensitive: true, Description: "API token (ipam_t_…). Or CLOUD_IPAM_TOKEN."},
	}}
}

func (p *ipamProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var url, token types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("url"), &url)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("token"), &token)...)
	u, t := url.ValueString(), token.ValueString()
	if url.IsNull() {
		u = os.Getenv("CLOUD_IPAM_URL")
	}
	if token.IsNull() {
		t = os.Getenv("CLOUD_IPAM_TOKEN")
	}
	if u == "" || t == "" {
		resp.Diagnostics.AddError("Missing configuration", "Set url and token, or CLOUD_IPAM_URL and CLOUD_IPAM_TOKEN.")
		return
	}
	c := newClient(u, t)
	resp.ResourceData, resp.DataSourceData = c, c
}

func (p *ipamProvider) Resources(context.Context) []func() resource.Resource {
	out := make([]func() resource.Resource, 0, len(specs))
	for _, s := range specs {
		out = append(out, func() resource.Resource { return &genericResource{spec: s} })
	}
	return out
}

func (p *ipamProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		func() datasource.DataSource { return &nextAvailable{} },
		func() datasource.DataSource { return &lookup{} },
	}
}
