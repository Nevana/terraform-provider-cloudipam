package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type client struct {
	url, token string
	http       *http.Client
}

func newClient(url, token string) *client {
	return &client{url: strings.TrimRight(url, "/"), token: token, http: &http.Client{Timeout: 30 * time.Second}}
}

// errNotFound marks a 404 so Read can drop the resource from state.
var errNotFound = errors.New("not found")

// errStale marks a 412: the object changed since Terraform last read it.
var errStale = errors.New("changed outside Terraform, run a refresh (terraform apply -refresh-only) and plan again")

// do sends a JSON request. ifMatch > 0 adds If-Match: "<revision>". It returns the decoded object (nil for 204).
func (c *client) do(ctx context.Context, method, path string, body any, ifMatch int64) (map[string]any, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if ifMatch > 0 {
		req.Header.Set("If-Match", fmt.Sprintf("%q", fmt.Sprint(ifMatch)))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return nil, apiError(resp.StatusCode, data)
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
