package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// answer serves one fixed response.
func answer(t *testing.T, status int, header map[string]string, body string) *client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for k, v := range header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c := newClient(srv.URL, "tok", "ua", nil)
	c.backoff = time.Millisecond
	return c
}

func TestErrorTellsWhatIsWrong(t *testing.T) {
	c := answer(t, 422, nil, `{"title":"Request failed validation","detail":"request failed validation","code":"VALIDATION_FAILED","request_id":"r1",
		"errors":[{"field":"alertmanager_url","message":"must be an absolute http(s) URL"}]}`)
	_, err := c.do(context.Background(), "PATCH", "/x", map[string]any{}, 0)
	if want := "422 VALIDATION_FAILED: Request failed validation\n- alertmanager_url: must be an absolute http(s) URL\nRequest id: r1"; err == nil || err.Error() != want {
		t.Errorf("got %q, want %q", err, want)
	}
	c = answer(t, 409, nil, `{"title":"CIDR overlaps","detail":"10.0.0.0/9 overlaps block \"main\" (10.0.0.0/8)","code":"CIDR_OVERLAP",
		"errors":[{"field":"cidr","message":"10.0.0.0/9 overlaps block \"main\" (10.0.0.0/8)"}],
		"conflicts":[{"kind":"block","name":"main","cidr":"10.0.0.0/8"},{"kind":"block","name":"lab","cidr":"10.64.0.0/16"}]}`)
	_, err = c.do(context.Background(), "POST", "/x", map[string]any{}, 0)
	if err == nil || strings.Count(err.Error(), "main") != 1 || !strings.Contains(err.Error(), `conflicts with block "lab" 10.64.0.0/16`) {
		t.Errorf("every conflict once, got %q", err)
	}
	c = answer(t, 500, nil, `<html>`)
	if _, err = c.do(context.Background(), "GET", "/x", nil, 0); err == nil || err.Error() != "unexpected status 500" {
		t.Errorf("got %q", err)
	}
}

// A field the server refuses is reported at its attribute.
func TestUnitErrorPointsAtAttribute(t *testing.T) {
	newFake(t)
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{
		{Config: `
resource "cloudipam_org" "o" {
  name        = "refused"
  hyperscaler = "aws"
  labels      = { team = "x" }
}`, ExpectError: regexp.MustCompile(`(?s)Create failed.*labels\s+= \{ team.*labels.team: is not allowed.*422 VALIDATION_FAILED`)},
	}})
}

// A redirect is an error: following it would turn a POST into a GET and lose the write.
func TestRedirectIsRefused(t *testing.T) {
	for _, code := range []int{301, 302, 303, 307, 308} {
		c := answer(t, code, map[string]string{"Location": "https://ipam.example.com/v1/orgs?state=secret"}, "")
		_, err := c.do(context.Background(), "POST", "/v1/orgs", map[string]any{}, 0)
		if err == nil || !strings.HasSuffix(err.Error(), "set url to https://ipam.example.com") {
			t.Errorf("%d: %v", code, err)
		}
	}
	c := answer(t, 302, map[string]string{"Location": "https://login.example.com/start?state=secret"}, "")
	if _, err := c.do(context.Background(), "GET", "/healthz", nil, 0); err == nil || !strings.Contains(err.Error(), "https://login.example.com/start;") || strings.Contains(err.Error(), "secret") {
		t.Errorf("sign-in page: %v", err)
	}
}

// 429 means "later" and does not use up the retries; the deadline ends the wait and the reason stays visible.
func TestRateLimitDoesNotCountAsFailure(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if n.Add(1) <= 10 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(429)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	c := newClient(srv.URL, "tok", "ua", nil)
	c.backoff, c.maxAttempts = time.Millisecond, 1
	if got, err := c.do(context.Background(), "POST", "/x", map[string]any{}, 0); err != nil || got["ok"] != true {
		t.Fatalf("after 10 times 429: %v %v", got, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	c = answer(t, 429, map[string]string{"Retry-After": "30"}, `{"title":"Too many requests","code":"TOO_MANY_REQUESTS"}`)
	if _, err := c.do(ctx, "GET", "/x", nil, 0); !errors.Is(err, context.DeadlineExceeded) || !hasStatus(err, 429) {
		t.Fatalf("a server that always answers 429: %v", err)
	}
}

func TestWaitHonoursRetryAfter(t *testing.T) {
	c := newClient("http://x", "tok", "ua", nil)
	for range 100 {
		if d := c.wait(1, &http.Response{Header: http.Header{"Retry-After": {"2"}}}); d < 2*time.Second || d > 4*time.Second {
			t.Fatalf("Retry-After 2: %v", d)
		}
		if d := c.wait(1000, nil); d < maxWait || d > 2*maxWait {
			t.Fatalf("attempt 1000: %v", d)
		}
	}
}

// A create without an answer may have worked; one that never left the machine has not.
func TestCreateWithoutAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, _ := w.(http.Hijacker).Hijack()
		_ = conn.Close()
	}))
	c := newClient(srv.URL, "tok", "ua", nil)
	if _, err := c.do(context.Background(), "POST", "/x", map[string]any{}, 0); !errors.Is(err, errNoAnswer) {
		t.Errorf("dropped connection: %v", err)
	}
	srv.Close()
	if _, err := c.do(context.Background(), "POST", "/x", map[string]any{}, 0); err == nil || errors.Is(err, errNoAnswer) {
		t.Errorf("refused connection: %v", err)
	}
}

func TestPathNeverLeavesTheEndpoint(t *testing.T) {
	stage := specs[2]
	for id, want := range map[string]string{"a?b": "/v1/stages/a%3Fb", "a/b": "/v1/stages/a%2Fb", "a%b": "/v1/stages/a%25b"} {
		if got := stage.item(id); got != want {
			t.Errorf("item(%q) = %q, want %q", id, got, want)
		}
	}
	c := newClient("http://127.0.0.1:1", "tok", "ua", nil)
	for _, id := range []string{"..", "."} {
		if _, err := c.do(context.Background(), "GET", stage.children(id), nil, 0); err == nil || !strings.Contains(err.Error(), "not a valid id") {
			t.Errorf("%q: %v", id, err)
		}
	}
}

func TestCheckServerBlamesTheRightAttribute(t *testing.T) {
	for status, want := range map[int]string{401: "token", 403: "token", 500: "url"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/auth/me" {
				w.WriteHeader(status)
				return
			}
			_, _ = w.Write([]byte(`{"version":"dev"}`))
		}))
		c := newClient(srv.URL, "tok", "ua", nil)
		if got, err := checkServer(context.Background(), c); got != want || err == nil {
			t.Errorf("%d: %q %v, want %q", status, got, err, want)
		}
		srv.Close()
	}
}

func TestLoopback(t *testing.T) {
	for host, want := range map[string]bool{"localhost": true, "ipam.localhost": true, "127.0.0.1": true, "127.9.0.1": true, "::1": true,
		"ipam.example.com": false, "10.0.0.1": false, "localhost.example.com": false} {
		if loopback(host) != want {
			t.Errorf("loopback(%q) = %v", host, !want)
		}
	}
}
