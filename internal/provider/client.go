package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

type client struct {
	url, token, userAgent string
	http                  *http.Client
	backoff               time.Duration // first retry delay, doubled per attempt
	maxAttempts           int           // 1 + the number of failed tries that are repeated
	gone                  sync.Map      // ids of objects found deleted, see (*genericResource).deleted
	locks                 sync.Map      // *sync.Mutex by name, see lock
}

const defaultMaxRetries = 3

// lock keeps parallel operations of this provider apart that read a shared object, change it and write it back.
func (c *client) lock(name string) (unlock func()) {
	mu, _ := c.locks.LoadOrStore(name, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	return mu.(*sync.Mutex).Unlock
}

func newClient(url, token, userAgent string, tr http.RoundTripper) *client {
	return &client{url: strings.TrimRight(url, "/"), token: token, userAgent: userAgent, backoff: 500 * time.Millisecond, maxAttempts: 1 + defaultMaxRetries,
		http: &http.Client{Timeout: 30 * time.Second, Transport: tr,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// do sends a JSON request and retries transient failures. ifMatch > 0 adds If-Match: "<revision>".
// It returns the decoded object (nil for 204).
func (c *client) do(ctx context.Context, method, path string, body any, ifMatch int64) (map[string]any, error) {
	// An id can never leave its place in the path: url.PathEscape keeps "." and "..", which servers resolve.
	for _, seg := range strings.Split(strings.SplitN(path, "?", 2)[0], "/") {
		if seg == "." || seg == ".." {
			return nil, fmt.Errorf("%q is not a valid id", seg)
		}
	}
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	if _, ok := ctx.Deadline(); !ok { // operations without a timeouts block must not wait for ever on a busy server
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultTimeout)
		defer cancel()
	}
	// A POST may have been processed when the connection drops or the gateway fails, so only GET, PATCH and DELETE
	// (the last two carry If-Match) are repeated then. 429 and 503 mean "not processed" and are retried for all.
	idempotent := method != http.MethodPost
	// The token is never logged; masking is a second line of defence for anything that ends up in a message or field.
	ctx = tflog.MaskAllFieldValuesStrings(tflog.MaskMessageStrings(ctx, c.token), c.token)
	limited := 0 // answers with 429; they only mean "later", so they do not count as failures
	for attempt := 1; ; attempt++ {
		var sent atomic.Bool
		rctx := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteHeaders: func() { sent.Store(true) }})
		req, err := http.NewRequestWithContext(rctx, method, c.url+path, bytes.NewReader(payload))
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
		tflog.Debug(ctx, "cloudipam request", map[string]any{"method": method, "path": path, "status": status,
			"duration_ms": time.Since(start).Milliseconds(), "attempt": attempt, "failed": err != nil})
		failures := attempt - limited
		if status == http.StatusTooManyRequests {
			limited++
		}
		retry := ctx.Err() == nil && (status == http.StatusTooManyRequests || failures < c.maxAttempts &&
			(err != nil && idempotent || status == 503 || idempotent && (status == 502 || status == 504)))
		if err == nil && status >= 300 {
			if err = redirected(resp, path); err == nil {
				err = apiError(status, data)
			}
		}
		if !retry {
			if err != nil {
				if !idempotent && sent.Load() && (status == 0 || status == 502 || status == 504) {
					err = fmt.Errorf("%w: %w", errNoAnswer, err)
				}
				return nil, err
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
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w while waiting to try again after: %w", ctx.Err(), err)
		case <-time.After(c.wait(attempt, resp)):
		}
	}
}

const maxWait = time.Minute

// wait is the time before the next try: what Retry-After asks for, or else a delay that doubles with each attempt.
// A random share on top keeps parallel requests from coming back all at once.
func (c *client) wait(attempt int, resp *http.Response) time.Duration {
	d := min(c.backoff<<min(attempt-1, 16), maxWait)
	if resp != nil {
		if secs, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && secs >= 0 {
			d = min(time.Duration(secs)*time.Second, maxWait)
		}
	}
	return d + rand.N(max(d, c.backoff))
}

// redirected explains a redirect. It is not followed: Go would repeat a POST as a GET, and the write would be lost.
func redirected(resp *http.Response, path string) error {
	loc, err := resp.Location()
	if err != nil || resp.StatusCode >= 400 {
		return nil
	}
	target := loc.Scheme + "://" + loc.Host + loc.Path // no query: it can hold a sign-in state
	if base, ok := strings.CutSuffix(target, strings.SplitN(path, "?", 2)[0]); ok {
		return fmt.Errorf("the server redirects to another address; set url to %s", base)
	}
	return fmt.Errorf("the server redirects to %s; set url to the address of cloudipam itself", target)
}
