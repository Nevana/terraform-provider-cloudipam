package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

type client struct {
	url, token, userAgent string
	http                  *http.Client
	backoff               time.Duration // first retry delay, doubled per attempt
	maxAttempts           int           // 1 + the number of retries
}

const defaultMaxRetries = 3

func newClient(url, token, userAgent string, tr http.RoundTripper) *client {
	return &client{url: strings.TrimRight(url, "/"), token: token, userAgent: userAgent, backoff: 500 * time.Millisecond, maxAttempts: 1 + defaultMaxRetries,
		http: &http.Client{Timeout: 30 * time.Second, Transport: tr}}
}

// errNotFound marks a 404 so Read can drop the resource from state.
var errNotFound = errors.New("not found")

// errStale marks a 412: the object changed since OpenTofu or Terraform last read it.
var errStale = errors.New("changed outside OpenTofu/Terraform, run `tofu apply -refresh-only` (or `terraform apply -refresh-only`) and plan again")

// do sends a JSON request and retries transient failures. ifMatch > 0 adds If-Match: "<revision>".
// It returns the decoded object (nil for 204).
func (c *client) do(ctx context.Context, method, path string, body any, ifMatch int64) (map[string]any, error) {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	// A POST may have been processed when the connection drops or the gateway fails, so only GET, PATCH and DELETE
	// (the last two carry If-Match) are repeated then. 429 and 503 mean "not processed" and are retried for all.
	idempotent := method != http.MethodPost
	// The token is never logged; masking is a second line of defence for anything that ends up in a message or field.
	ctx = tflog.MaskAllFieldValuesStrings(tflog.MaskMessageStrings(ctx, c.token), c.token)
	for attempt := 1; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, c.url+path, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", c.userAgent)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if ifMatch > 0 {
			req.Header.Set("If-Match", fmt.Sprintf("%q", fmt.Sprint(ifMatch)))
		}
		start := time.Now()
		resp, err := c.http.Do(req)
		var data []byte
		status := 0
		if err == nil {
			status = resp.StatusCode
			data, err = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
		}
		tflog.Debug(ctx, "cloud-ipam request", map[string]any{"method": method, "path": path, "status": status,
			"duration_ms": time.Since(start).Milliseconds(), "attempt": attempt, "failed": err != nil})
		retry := attempt < c.maxAttempts && ctx.Err() == nil &&
			(err != nil && idempotent || status == 429 || status == 503 || idempotent && (status == 502 || status == 504))
		if !retry {
			if err != nil {
				return nil, err
			}
			if status >= 300 {
				return nil, apiError(status, data)
			}
			if len(data) == 0 {
				return nil, nil
			}
			var out map[string]any
			if err := json.Unmarshal(data, &out); err != nil {
				return nil, fmt.Errorf("decode response: %w", err)
			}
			return out, nil
		}
		wait := c.backoff<<(attempt-1) + rand.N(c.backoff)
		if resp != nil {
			if secs, e := strconv.Atoi(resp.Header.Get("Retry-After")); e == nil && secs >= 0 {
				wait = min(time.Duration(secs)*time.Second, time.Minute)
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
}

func apiError(status int, data []byte) error {
	switch status {
	case http.StatusNotFound:
		return errNotFound
	case http.StatusPreconditionFailed:
		return errStale
	}
	var p struct {
		Title, Detail string
		Code          string
	}
	if json.Unmarshal(data, &p) == nil && (p.Detail != "" || p.Title != "") {
		return fmt.Errorf("%d %s: %s", status, p.Code, strings.TrimSpace(p.Title+" "+p.Detail))
	}
	return fmt.Errorf("unexpected status %d", status)
}
