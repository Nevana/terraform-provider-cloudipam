package provider

import (
	"bytes"
	"context"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflogtest"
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
	c := newClient(srv.URL+"/", "tok", "ua", nil)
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

func TestClientRetry(t *testing.T) {
	var n atomic.Int32
	var ua string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua = r.Header.Get("User-Agent")
		switch r.URL.Path {
		case "/flaky": // 429 with Retry-After: 0, then 503, then ok
			if n.Add(1) == 1 {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(429)
			} else if n.Load() == 2 {
				w.WriteHeader(503)
			} else {
				_, _ = w.Write([]byte(`{"ok":true}`))
			}
		default: // 502 always
			n.Add(1)
			w.WriteHeader(502)
		}
	}))
	defer srv.Close()
	c := newClient(srv.URL, "tok", "terraform-provider-cloud-ipam/1 (Terraform 1.9)", nil)
	c.backoff = time.Millisecond
	ctx := context.Background()
	if got, err := c.do(ctx, "GET", "/flaky", nil, 0); err != nil || got["ok"] != true || n.Load() != 3 {
		t.Fatalf("flaky: %v %v after %d", got, err, n.Load())
	}
	if ua != "terraform-provider-cloud-ipam/1 (Terraform 1.9)" {
		t.Fatalf("user agent %q", ua)
	}
	n.Store(0)
	if _, err := c.do(ctx, "POST", "/bad", map[string]any{}, 0); err == nil || n.Load() != 1 {
		t.Fatalf("POST 502 must not retry: %v after %d", err, n.Load())
	}
	n.Store(0)
	if _, err := c.do(ctx, "GET", "/bad", nil, 0); err == nil || n.Load() != int32(c.maxAttempts) {
		t.Fatalf("GET 502: %v after %d", err, n.Load())
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	c.backoff = time.Hour
	if _, err := c.do(cctx, "GET", "/bad", nil, 0); err == nil {
		t.Fatal("cancelled context must stop")
	}
}

func TestTransportCA(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) }))
	defer srv.Close()
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	call := func(caPEM string, insecure bool) error {
		tr, err := transport(caPEM, "", insecure)
		if err != nil {
			return err
		}
		c := newClient(srv.URL, "tok", "ua", tr)
		c.backoff = time.Millisecond
		_, err = c.do(context.Background(), "POST", "/", nil, 0)
		return err
	}
	if call("", false) == nil {
		t.Error("untrusted certificate must fail")
	}
	if err := call(pemText, false); err != nil {
		t.Errorf("with CA: %v", err)
	}
	if err := call("", true); err != nil {
		t.Errorf("insecure: %v", err)
	}
	if _, err := transport(pemText, "", true); err == nil {
		t.Error("insecure with CA must be rejected")
	}
	if _, err := transport("junk", "", false); err == nil {
		t.Error("invalid PEM must be rejected")
	}
}

// Cancelling while the client waits between retries stops it at once.
func TestClientCancelDuringBackoff(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer srv.Close()
	c := newClient(srv.URL, "tok", "ua", nil)
	c.backoff = time.Hour
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := c.do(ctx, "GET", "/x", nil, 0); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
		t.Fatalf("err %v after %v, want the context error right away", err, time.Since(start))
	}
}

// One debug line per request, and the token appears in no line.
func TestClientLogsWithoutToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail" {
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"detail":"echo secret-token"}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	var buf bytes.Buffer
	ctx := tflogtest.RootLogger(context.Background(), &buf)
	c := newClient(srv.URL, "secret-token", "ua", nil)
	_, _ = c.do(ctx, "GET", "/ok", nil, 0)
	_, _ = c.do(ctx, "PATCH", "/ok", map[string]any{"a": "secret-token"}, 3)
	_, _ = c.do(ctx, "GET", "/fail", nil, 0)
	if strings.Contains(buf.String(), "secret-token") {
		t.Fatalf("token in log:\n%s", buf.String())
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], `"method":"GET"`) || !strings.Contains(lines[2], `"status":404`) {
		t.Fatalf("want 3 request lines, got %d:\n%s", len(lines), buf.String())
	}
}
