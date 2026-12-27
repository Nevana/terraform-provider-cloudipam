package provider

import (
	"context"
	"fmt"
	"net/netip"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Plan-time checks for what needs no server data. Overlap, containment and the existence of types stay with
// the server.

var (
	slugRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	dnsRE  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
)

// stringCheck validates a known string value; unknown and null values pass.
type stringCheck struct {
	desc string
	bad  func(string) string // returns a problem, or "" when the value is fine
}

func (c stringCheck) Description(context.Context) string         { return c.desc }
func (c stringCheck) MarkdownDescription(context.Context) string { return c.desc }
func (c stringCheck) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if p := c.bad(req.ConfigValue.ValueString()); p != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", p)
	}
}

func matches(re *regexp.Regexp, what string, max int) stringCheck {
	return stringCheck{desc: what, bad: func(s string) string {
		if len(s) > max || !re.MatchString(s) {
			return fmt.Sprintf("%q is not %s.", s, what)
		}
		return ""
	}}
}

var (
	slugCheck = matches(slugRE, "a lower-case slug (a-z, 0-9 and -, at most 63 characters, starting and ending with a letter or digit)", 63)
	dnsCheck  = matches(dnsRE, "a lower-case DNS name (labels of a-z, 0-9 and -, at most 253 characters)", 253)
	uuidRE    = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	uuidCheck = matches(uuidRE, "an id (a lower-case UUID)", 36)
	// domainCheck wants lower case because the server stores domains so.
	domainCheck = matches(regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`), "a lower-case domain such as example.com", 253)
	cidrCheck   = stringCheck{desc: "an IPv4 or IPv6 prefix in canonical form", bad: func(s string) string {
		p, err := netip.ParsePrefix(s)
		switch {
		case err != nil:
			return fmt.Sprintf("%q is not a CIDR such as 10.0.0.0/16 or fd00:10::/48.", s)
		case p != p.Masked():
			return fmt.Sprintf("%q has host bits set; use %s.", s, p.Masked())
		case s != p.String(): // the server stores the canonical form, which would not match the plan
			return fmt.Sprintf("%q is not in canonical form; use %s.", s, p)
		}
		return ""
	}}
)

func lengthAtMost(n int) stringCheck {
	return stringCheck{desc: fmt.Sprintf("at most %d characters", n), bad: func(s string) string {
		if len(s) > n {
			return fmt.Sprintf("must be at most %d characters, got %d.", n, len(s))
		}
		return ""
	}}
}

// stringValidators picks the checks for a string field of the given resource type.
func stringValidators(typeName, field string) []validator.String {
	switch field {
	case "name":
		if typeName == "org" {
			return []validator.String{dnsCheck}
		}
		return []validator.String{slugCheck}
	case "hyperscaler", "stage_type", "subnet_type", "slug":
		return []validator.String{slugCheck}
	case "cidr":
		return []validator.String{cidrCheck}
	case "display_name":
		return []validator.String{lengthAtMost(128)}
	case "description":
		return []validator.String{lengthAtMost(2048)}
	}
	return nil
}

type prefixLengthCheck struct{}

func (prefixLengthCheck) Description(context.Context) string         { return "between 0 and 128" }
func (prefixLengthCheck) MarkdownDescription(context.Context) string { return "between 0 and 128" }
func (prefixLengthCheck) ValidateInt64(_ context.Context, req validator.Int64Request, resp *validator.Int64Response) {
	if v := req.ConfigValue; !v.IsNull() && !v.IsUnknown() && (v.ValueInt64() < 0 || v.ValueInt64() > 128) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", fmt.Sprintf("prefix_length must be between 0 and 128, got %d.", v.ValueInt64()))
	}
}

type labelsCheck struct{}

func (labelsCheck) Description(context.Context) string {
	return "at most 64 labels; keys up to 63, values up to 256 characters"
}
func (c labelsCheck) MarkdownDescription(ctx context.Context) string { return c.Description(ctx) }
func (labelsCheck) ValidateMap(_ context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	els := req.ConfigValue.Elements()
	if len(els) > 64 {
		resp.Diagnostics.AddAttributeError(req.Path, "Too many labels", fmt.Sprintf("At most 64 labels are allowed, got %d.", len(els)))
	}
	for k, e := range els {
		if k == "" || len(k) > 63 {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid label key", fmt.Sprintf("Label key %q must be 1 to 63 characters.", k))
		}
		if s, ok := e.(types.String); ok && !s.IsUnknown() && len(s.ValueString()) > 256 {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid label value", fmt.Sprintf("The value of label %q is longer than 256 characters.", k))
		}
	}
}

// cidrXORPrefix rejects cidr together with prefix_length, so the plan fails instead of the apply.
type cidrXORPrefix struct{}

func (cidrXORPrefix) Description(context.Context) string {
	return "cidr and prefix_length are mutually exclusive"
}
func (cidrXORPrefix) MarkdownDescription(context.Context) string {
	return "`cidr` and `prefix_length` are mutually exclusive"
}
func (cidrXORPrefix) ValidateResource(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cidr types.String
	var pl types.Int64
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("cidr"), &cidr)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("prefix_length"), &pl)...)
	if !cidr.IsNull() && !pl.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("prefix_length"), "Conflicting attributes", "cidr and prefix_length are mutually exclusive.")
	}
}

// ConfigValidators implements resource.ResourceWithConfigValidators for resources that take both attributes.
func (r *genericResource) ConfigValidators(context.Context) []resource.ConfigValidator {
	if r.schemaVersion() == 0 {
		return nil
	}
	return []resource.ConfigValidator{cidrXORPrefix{}}
}

// eachString applies a check to every known element of a set of strings.
type eachString struct{ check stringCheck }

func (e eachString) Description(context.Context) string         { return "each " + e.check.desc }
func (e eachString) MarkdownDescription(context.Context) string { return "each " + e.check.desc }
func (e eachString) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	for _, el := range req.ConfigValue.Elements() {
		if s, ok := el.(types.String); ok && !s.IsNull() && !s.IsUnknown() {
			if p := e.check.bad(s.ValueString()); p != "" {
				resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", p)
			}
		}
	}
}
