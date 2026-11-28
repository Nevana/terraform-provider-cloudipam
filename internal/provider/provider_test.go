package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func TestConfigure(t *testing.T) {
	p := &ipamProvider{version: "test"}
	var sch provider.SchemaResponse
	p.Schema(context.Background(), provider.SchemaRequest{}, &sch)
	str := tftypes.String
	typ := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"url": str, "token": str, "ca_cert_file": str, "ca_cert_pem": str, "insecure": tftypes.Bool}}
	t.Setenv("CLOUD_IPAM_URL", "")
	t.Setenv("CLOUD_IPAM_TOKEN", "")
	for name, tc := range map[string]struct {
		url, token tftypes.Value
		wantAttr   string // "" means no error
	}{
		"ok":            {tftypes.NewValue(str, "https://ipam.example.com"), tftypes.NewValue(str, "t"), ""},
		"unknown token": {tftypes.NewValue(str, "https://ipam.example.com"), tftypes.NewValue(str, tftypes.UnknownValue), "token"},
		"unknown url":   {tftypes.NewValue(str, tftypes.UnknownValue), tftypes.NewValue(str, "t"), "url"},
		"no scheme":     {tftypes.NewValue(str, "ipam.example.com"), tftypes.NewValue(str, "t"), "url"},
		"ftp":           {tftypes.NewValue(str, "ftp://ipam.example.com"), tftypes.NewValue(str, "t"), "url"},
	} {
		t.Run(name, func(t *testing.T) {
			raw := tftypes.NewValue(typ, map[string]tftypes.Value{"url": tc.url, "token": tc.token,
				"ca_cert_file": tftypes.NewValue(str, nil), "ca_cert_pem": tftypes.NewValue(str, nil), "insecure": tftypes.NewValue(tftypes.Bool, nil)})
			var resp provider.ConfigureResponse
			p.Configure(context.Background(), provider.ConfigureRequest{Config: tfsdk.Config{Raw: raw, Schema: sch.Schema}}, &resp)
			if tc.wantAttr == "" {
				if resp.Diagnostics.HasError() || resp.ResourceData == nil {
					t.Fatalf("unexpected: %v", resp.Diagnostics)
				}
				return
			}
			if !resp.Diagnostics.HasError() {
				t.Fatal("expected error")
			}
			if d, ok := resp.Diagnostics.Errors()[0].(diag.DiagnosticWithPath); !ok || d.Path().String() != tc.wantAttr {
				t.Fatalf("error does not name %s: %v", tc.wantAttr, resp.Diagnostics)
			}
		})
	}
}
