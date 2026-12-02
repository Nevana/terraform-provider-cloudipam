package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
)

// The sweeper deletes only tfacc- orgs, follows the cursor, and sends the revision as If-Match.
func TestSweepOrgsDeletesOnlyTestOrgs(t *testing.T) {
	var mu sync.Mutex
	var deleted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/orgs" && r.URL.Query().Get("cursor") == "":
			_, _ = fmt.Fprint(w, `{"items":[{"id":"o1","name":"tfacc-hierarchy-1a","revision":3},{"id":"o2","name":"prod","revision":1}],"next_cursor":"p2"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/orgs" && r.URL.Query().Get("cursor") == "p2":
			_, _ = fmt.Fprint(w, `{"items":[{"id":"o3","name":"tfacc-grow-2b","revision":1},{"id":"o4","name":"tfaccess","revision":1}],"next_cursor":null}`)
		case r.Method == http.MethodDelete:
			mu.Lock()
			deleted = append(deleted, r.URL.Path+"?"+r.URL.RawQuery+" If-Match="+r.Header.Get("If-Match"))
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	if err := sweepOrgs(context.Background(), newClient(srv.URL, "token", "test", nil)); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`/v1/orgs/o1?recursive=true If-Match="3"`,
		`/v1/orgs/o3?recursive=true If-Match="1"`,
	}
	if !reflect.DeepEqual(deleted, want) {
		t.Fatalf("deleted %q, want %q", deleted, want)
	}
}

func TestSweepOrgsNeedsCredentials(t *testing.T) {
	if err := sweepOrgs(context.Background(), newClient("", "", "test", nil)); err == nil {
		t.Fatal("want an error without CLOUD_IPAM_URL and CLOUD_IPAM_TOKEN")
	}
}
