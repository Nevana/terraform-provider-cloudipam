package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("auth header %q", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/ok":
			if r.Header.Get("If-Match") != `"3"` {
				t.Errorf("If-Match %q", r.Header.Get("If-Match"))
			}
			_, _ = w.Write([]byte(`{"revision":4}`))
		case "/gone":
			w.WriteHeader(404)
		case "/stale":
			w.WriteHeader(412)
		default:
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(409)
			_, _ = w.Write([]byte(`{"title":"Conflict","detail":"overlaps 10.0.0.0/8","code":"OVERLAP"}`))
		}
	}))
	defer srv.Close()
	c := newClient(srv.URL+"/", "tok")
	ctx := context.Background()
	if got, err := c.do(ctx, "PATCH", "/ok", map[string]any{}, 3); err != nil || got["revision"] != float64(4) {
		t.Fatalf("ok: %v %v", got, err)
	}
	if _, err := c.do(ctx, "GET", "/gone", nil, 0); err != errNotFound {
		t.Fatalf("404: %v", err)
	}
	if _, err := c.do(ctx, "GET", "/stale", nil, 0); err != errStale {
		t.Fatalf("412: %v", err)
	}
	if _, err := c.do(ctx, "GET", "/x", nil, 0); err == nil || err.Error() != "409 OVERLAP: Conflict overlaps 10.0.0.0/8" {
		t.Fatalf("problem: %v", err)
	}
}
