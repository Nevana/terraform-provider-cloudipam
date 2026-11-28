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
	typ := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"url": str, "token": str, "ca_cert_file": str, "ca_cert_pem": str, "insecure": tftypes.Bool, "request_timeout": tftypes.Number, "max_retries": tftypes.Number}}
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
				"ca_cert_file": tftypes.NewValue(str, nil), "ca_cert_pem": tftypes.NewValue(str, nil), "insecure": tftypes.NewValue(tftypes.Bool, nil),
				"request_timeout": tftypes.NewValue(tftypes.Number, nil), "max_retries": tftypes.NewValue(tftypes.Number, nil)})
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

func TestConfigureTimeoutAndRetries(t *testing.T) {
	p := &ipamProvider{version: "test"}
	var sch provider.SchemaResponse
	p.Schema(context.Background(), provider.SchemaRequest{}, &sch)
	str, num := tftypes.String, tftypes.Number
	typ := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"url": str, "token": str, "ca_cert_file": str, "ca_cert_pem": str,
		"insecure": tftypes.Bool, "request_timeout": num, "max_retries": num}}
	for name, tc := range map[string]struct {
		timeout, retries any
		wantErr          bool
		attempts         int
		secs             float64
	}{
		"defaults":      {nil, nil, false, 4, 30},
		"set":           {5, 0, false, 1, 5},
		"timeout zero":  {0, nil, true, 0, 0},
		"retries large": {nil, 11, true, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			raw := tftypes.NewValue(typ, map[string]tftypes.Value{"url": tftypes.NewValue(str, "https://ipam.example.com"), "token": tftypes.NewValue(str, "t"),
				"ca_cert_file": tftypes.NewValue(str, nil), "ca_cert_pem": tftypes.NewValue(str, nil), "insecure": tftypes.NewValue(tftypes.Bool, nil),
				"request_timeout": tftypes.NewValue(num, tc.timeout), "max_retries": tftypes.NewValue(num, tc.retries)})
			var resp provider.ConfigureResponse
			p.Configure(context.Background(), provider.ConfigureRequest{Config: tfsdk.Config{Raw: raw, Schema: sch.Schema}}, &resp)
			if resp.Diagnostics.HasError() != tc.wantErr {
				t.Fatalf("error = %v, want %v: %v", resp.Diagnostics.HasError(), tc.wantErr, resp.Diagnostics)
			}
			if tc.wantErr {
				return
			}
			c := resp.ResourceData.(*client)
			if c.maxAttempts != tc.attempts || c.http.Timeout.Seconds() != tc.secs {
				t.Errorf("attempts %d timeout %v, want %d and %vs", c.maxAttempts, c.http.Timeout, tc.attempts, tc.secs)
			}
		})
	}
}
