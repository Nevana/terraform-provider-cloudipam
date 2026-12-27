// Package provider implements the cloudipam Terraform and OpenTofu provider.
package provider

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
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
		"url":   schema.StringAttribute{Optional: true, Description: "Base URL of cloudipam (http:// or https://). Or CLOUDIPAM_URL."},
		"token": schema.StringAttribute{Optional: true, Sensitive: true, Description: "API token (ipam_t_…). Or CLOUDIPAM_TOKEN."},
		"ca_cert_file": schema.StringAttribute{Optional: true, Description: "Path to a PEM file with the CA that signed the server certificate. " +
			"Or CLOUDIPAM_CA_CERT. Added to the system roots."},
		"ca_cert_pem":     schema.StringAttribute{Optional: true, Description: "PEM text of the CA that signed the server certificate. Added to the system roots."},
		"request_timeout": schema.Int64Attribute{Optional: true, Description: "Timeout of one HTTP request in seconds, 1 to 600. Default 30."},
		"max_retries": schema.Int64Attribute{Optional: true, Description: "How often a failed request is retried (network errors, 502, 503, 504; " +
			"a POST only on 503), 0 to 10. Default 3. Waits grow exponentially and honour Retry-After. A 429 does not count: the provider waits " +
			"until the server accepts the request or the operation times out."},
		"skip_validation": schema.BoolAttribute{Optional: true, Description: "Do not contact the server while configuring the provider " +
			"(by default it checks the url, the token and the server version). Use it for plans without network access."},
		"insecure": schema.BoolAttribute{Optional: true, Description: "Skip TLS certificate verification. Or CLOUDIPAM_INSECURE=true. " +
			"WARNING: this removes protection against man-in-the-middle attacks and exposes the token; use a CA instead."},
	}}
}

func (p *ipamProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg struct {
		URL, Token, CAFile, CAPEM  types.String
		Insecure                   types.Bool
		RequestTimeout, MaxRetries types.Int64
		SkipValidation             types.Bool
	}
	for name, dst := range map[string]any{"url": &cfg.URL, "token": &cfg.Token, "ca_cert_file": &cfg.CAFile, "ca_cert_pem": &cfg.CAPEM, "insecure": &cfg.Insecure,
		"request_timeout": &cfg.RequestTimeout, "max_retries": &cfg.MaxRetries, "skip_validation": &cfg.SkipValidation} {
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(name), dst)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	// Unknown means "computed by another resource": ValueString() would be "" and read as missing.
	for name, v := range map[string]types.String{"url": cfg.URL, "token": cfg.Token, "ca_cert_file": cfg.CAFile, "ca_cert_pem": cfg.CAPEM} {
		if v.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Unknown value",
				fmt.Sprintf("The provider cannot be configured while %s is unknown. It must be known at plan time.", name))
		}
	}
	if cfg.Insecure.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("insecure"), "Unknown value", "insecure must be known at plan time.")
	}
	for name, c := range map[string]struct {
		v        types.Int64
		min, max int64
	}{"request_timeout": {cfg.RequestTimeout, 1, 600}, "max_retries": {cfg.MaxRetries, 0, 10}} {
		switch {
		case c.v.IsUnknown():
			resp.Diagnostics.AddAttributeError(path.Root(name), "Unknown value", name+" must be known at plan time.")
		case !c.v.IsNull() && (c.v.ValueInt64() < c.min || c.v.ValueInt64() > c.max):
			resp.Diagnostics.AddAttributeError(path.Root(name), "Invalid value", fmt.Sprintf("%s must be between %d and %d.", name, c.min, c.max))
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}
	orEnv := func(v types.String, env string) string {
		if v.IsNull() {
			return os.Getenv(env)
		}
		return v.ValueString()
	}
	u, t := orEnv(cfg.URL, "CLOUDIPAM_URL"), orEnv(cfg.Token, "CLOUDIPAM_TOKEN")
	if u == "" || t == "" {
		resp.Diagnostics.AddError("Missing configuration", "Set url and token, or CLOUDIPAM_URL and CLOUDIPAM_TOKEN.")
		return
	}
	pu, err := url.Parse(u)
	if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
		resp.Diagnostics.AddAttributeError(path.Root("url"), "Invalid url", "url must start with http:// or https:// and include a host.")
		return
	}
	if pu.Scheme == "http" && !loopback(pu.Hostname()) {
		resp.Diagnostics.AddAttributeWarning(path.Root("url"), "The token is sent unencrypted",
			"url uses http://, so everyone on the network path can read the API token. Use https://.")
	}
	insecure := cfg.Insecure.ValueBool()
	if cfg.Insecure.IsNull() {
		insecure, _ = strconv.ParseBool(os.Getenv("CLOUDIPAM_INSECURE"))
	}
	tr, err := transport(cfg.CAPEM.ValueString(), orEnv(cfg.CAFile, "CLOUDIPAM_CA_CERT"), insecure)
	if err != nil {
		resp.Diagnostics.AddError("Invalid TLS configuration", err.Error())
		return
	}
	c := newClient(u, t, fmt.Sprintf("terraform-provider-cloudipam/%s (OpenTofu/Terraform %s)", p.version, req.TerraformVersion), tr)
	if !cfg.RequestTimeout.IsNull() {
		c.http.Timeout = time.Duration(cfg.RequestTimeout.ValueInt64()) * time.Second
	}
	if !cfg.MaxRetries.IsNull() {
		c.maxAttempts = 1 + int(cfg.MaxRetries.ValueInt64())
	}
	if !cfg.SkipValidation.ValueBool() {
		if name, err := checkServer(ctx, c); err != nil {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Cannot use the cloudipam server", err.Error()+
				"\nSet skip_validation = true to configure the provider without contacting the server.")
			return
		}
	}
	resp.ResourceData, resp.DataSourceData, resp.EphemeralResourceData = c, c, c
}

// loopback reports whether host is this machine, where http:// is fine.
func loopback(host string) bool {
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback() || host == "localhost" || strings.HasSuffix(host, ".localhost")
}

// transport builds the HTTP transport; with no CA and no insecure it is a plain default.
func transport(caPEM, caFile string, insecure bool) (http.RoundTripper, error) {
	if caPEM == "" && caFile == "" && !insecure {
		return nil, nil
	}
	if insecure && (caPEM != "" || caFile != "") {
		return nil, fmt.Errorf("insecure cannot be combined with a CA certificate")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if insecure {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // explicit opt-in, documented
		return tr, nil
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	if caFile != "" {
		b, err := os.ReadFile(caFile)
		if err != nil {
			return nil, err
		}
		caPEM += "\n" + string(b)
	}
	if !pool.AppendCertsFromPEM([]byte(caPEM)) {
		return nil, fmt.Errorf("no valid PEM certificate found in ca_cert_pem or ca_cert_file")
	}
	tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	return tr, nil
}

func (p *ipamProvider) Resources(context.Context) []func() resource.Resource {
	out := make([]func() resource.Resource, 0, len(specs))
	for _, s := range specs {
		out = append(out, func() resource.Resource { return &genericResource{spec: s} })
	}
	return append(out,
		func() resource.Resource { return &roleResource{} },
		func() resource.Resource { return &iamMemberResource{} },
		func() resource.Resource { return &userResource{} },
		func() resource.Resource { return &groupResource{} },
		func() resource.Resource { return &saResource{} },
		func() resource.Resource { return &tokenResource{} },
		func() resource.Resource { return &idpResource{} },
		func() resource.Resource { return &settingsResource{} },
		func() resource.Resource { return &webhookResource{} })
}

func (p *ipamProvider) DataSources(context.Context) []func() datasource.DataSource {
	out := []func() datasource.DataSource{
		func() datasource.DataSource { return &nextAvailable{} },
		func() datasource.DataSource { return &lookup{} },
	}
	for _, s := range specs {
		out = append(out, func() datasource.DataSource { return &objectData{spec: s} })
		if _, ok := listFilters[s.typeName]; ok {
			out = append(out, func() datasource.DataSource { return &listData{spec: s} })
		}
	}
	for _, s := range iamSpecs {
		out = append(out, func() datasource.DataSource { return &iamData{spec: s} })
	}
	return out
}

// EphemeralResources implements provider.ProviderWithEphemeralResources. Older versions of OpenTofu ignore them.
func (p *ipamProvider) EphemeralResources(context.Context) []func() ephemeral.EphemeralResource {
	return []func() ephemeral.EphemeralResource{func() ephemeral.EphemeralResource { return &ephemeralToken{} }}
}
