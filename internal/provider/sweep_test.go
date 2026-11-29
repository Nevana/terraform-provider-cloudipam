package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// testOrgPrefix marks every org an acceptance test creates. The sweeper deletes only orgs with this prefix.
const testOrgPrefix = "tfacc-"

// TestMain lets `go test -sweep=all` run the sweepers. Normal runs are unchanged.
func TestMain(m *testing.M) {
	resource.TestMain(m)
}

func init() {
	resource.AddTestSweepers("cloudipam_org", &resource.Sweeper{
		Name: "cloudipam_org",
		F: func(_ string) error {
			return sweepOrgs(context.Background(), newClient(os.Getenv("CLOUD_IPAM_URL"), os.Getenv("CLOUD_IPAM_TOKEN"), "sweeper", nil))
		},
	})
}

// sweepOrgs deletes, with their children, every org whose name starts with testOrgPrefix. An acceptance test that
// aborts leaves its orgs behind; the next run must not fail on them. It keeps going after a failed delete and
// returns all failures together.
func sweepOrgs(ctx context.Context, c *client) error {
	if c.url == "" || c.token == "" {
		return errors.New("set CLOUD_IPAM_URL and CLOUD_IPAM_TOKEN to sweep orgs")
	}
	type victim struct {
		id  string
		rev int64
	}
	var victims []victim
	for cursor := ""; ; {
		p := "/v1/orgs?limit=100"
		if cursor != "" {
			p += "&cursor=" + url.QueryEscape(cursor)
		}
		page, err := c.do(ctx, http.MethodGet, p, nil, 0)
		if err != nil {
			return fmt.Errorf("list orgs: %w", err)
		}
		items, _ := page["items"].([]any)
		for _, it := range items {
			o, _ := it.(map[string]any)
			name, _ := o["name"].(string)
			id, _ := o["id"].(string)
			if id == "" || !strings.HasPrefix(name, testOrgPrefix) {
				continue
			}
			rev, _ := o["revision"].(float64)
			victims = append(victims, victim{id: id, rev: int64(rev)})
		}
		if cursor, _ = page["next_cursor"].(string); cursor == "" {
			break
		}
	}
	var errs []error
	for _, v := range victims {
		p := "/v1/orgs/" + url.PathEscape(v.id) + "?recursive=true"
		if _, err := c.do(ctx, http.MethodDelete, p, nil, v.rev); err != nil {
			errs = append(errs, fmt.Errorf("delete org %s: %w", v.id, err))
		}
	}
	return errors.Join(errs...)
}
