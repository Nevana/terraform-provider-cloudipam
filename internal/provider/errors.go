package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
)

// errNotFound marks a 404 so Read can drop the resource from state.
var errNotFound = errors.New("not found")

// errStale marks a 412: the object changed since OpenTofu or Terraform last read it.
var errStale = errors.New("changed outside OpenTofu/Terraform, run `tofu apply -refresh-only` (or `terraform apply -refresh-only`) and plan again")

// errNoAnswer marks a create that reached the server but got no usable answer: the object may exist.
var errNoAnswer = errors.New("the server may have created the object, but its answer did not arrive")

// apiErr is a problem the server reported (RFC 9457).
type apiErr struct {
	Status    int    `json:"-"`
	Title     string `json:"title"`
	Detail    string `json:"detail"`
	Code      string `json:"code"`
	RequestID string `json:"request_id"`
	Errors    []struct {
		Field   string `json:"field"`
		Message string `json:"message"`
	} `json:"errors"`
	Conflicts []struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
		CIDR string `json:"cidr"`
	} `json:"conflicts"`
}

func apiError(status int, data []byte) error {
	switch status {
	case http.StatusNotFound:
		return errNotFound
	case http.StatusPreconditionFailed:
		return errStale
	}
	e := &apiErr{}
	_ = json.Unmarshal(data, e) // a gateway may answer with HTML: then only the status is known
	e.Status = status
	return e
}

func hasStatus(err error, codes ...int) bool {
	var e *apiErr
	if !errors.As(err, &e) {
		return false
	}
	for _, c := range codes {
		if e.Status == c {
			return true
		}
	}
	return false
}

// head is the first line, without a text that only repeats the one before it.
func (e *apiErr) head() string {
	if e.Title == "" && e.Detail == "" {
		return fmt.Sprintf("unexpected status %d", e.Status)
	}
	text := e.Title
	switch {
	case text == "":
		text = e.Detail
	case e.Detail != "" && !strings.EqualFold(e.Title, e.Detail):
		text += ": " + e.Detail
	}
	return strings.TrimSpace(fmt.Sprintf("%d %s", e.Status, e.Code)) + ": " + text
}

// tail names the conflicting nodes the text before does not mention, and the request id.
func (e *apiErr) tail(before string) string {
	var out strings.Builder
	for _, c := range e.Conflicts {
		if !strings.Contains(before, c.Name) || !strings.Contains(before, c.CIDR) {
			out.WriteString("\n" + strings.TrimSpace(fmt.Sprintf("- conflicts with %s %q %s", c.Kind, c.Name, c.CIDR)))
		}
	}
	if e.RequestID != "" {
		out.WriteString("\nRequest id: " + e.RequestID)
	}
	return out.String()
}

func (e *apiErr) Error() string {
	out := e.head()
	for _, f := range e.Errors {
		if !strings.Contains(out, f.Message) {
			out += "\n- " + strings.TrimPrefix(f.Field+": "+f.Message, ": ")
		}
	}
	return out + e.tail(out)
}

// addError reports err. Fields the server refused are reported at the attribute they belong to, when the schema of st
// has one.
func addError(ctx context.Context, diags *diag.Diagnostics, summary string, err error, st tfsdk.State) {
	var e *apiErr
	if !errors.As(err, &e) || len(e.Errors) == 0 || st.Schema == nil {
		diags.AddError(summary, err.Error())
		return
	}
	rest := *e
	rest.Errors = nil
	placed := diag.Diagnostics{}
	for _, f := range e.Errors {
		root := path.Root(f.Field[:max(0, len(f.Field)-len(strings.TrimLeft(f.Field, "abcdefghijklmnopqrstuvwxyz0123456789_")))])
		if _, d := st.Schema.AttributeAtPath(ctx, root); d.HasError() {
			rest.Errors = append(rest.Errors, f)
			continue
		}
		msg := f.Message
		if f.Field != root.String() {
			msg = f.Field + ": " + msg
		}
		placed.AddAttributeError(root, summary, fmt.Sprintf("%s\n%d %s", msg, e.Status, e.Code)+e.tail(msg))
	}
	diags.Append(placed...)
	if len(rest.Errors) > 0 {
		diags.AddError(summary, rest.Error())
	}
}

// addCreateError is addError for a create. It explains how to adopt an object that exists although no answer came.
func addCreateError(ctx context.Context, diags *diag.Diagnostics, typeName string, err error, st tfsdk.State) {
	if errors.Is(err, errNoAnswer) {
		diags.AddError("Create failed", fmt.Sprintf("%s.\nCheck whether it exists. If it does, adopt it before the next apply with "+
			"`tofu import cloudipam_%s.<name> <import id>`.", err, typeName))
		return
	}
	addError(ctx, diags, "Create failed", err, st)
}
