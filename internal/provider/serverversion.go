package provider

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
)

// minServerVersion is the oldest cloudipam with the API the provider uses (in-place cidr, catalogs, labels as objects).
var minServerVersion = [3]int{0, 1, 0}

var versionRE = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)`)

// parseVersion reads the leading major.minor.patch; pre-release and build suffixes are ignored.
// ok is false for anything else (for example "dev").
func parseVersion(s string) (v [3]int, ok bool) {
	m := versionRE.FindStringSubmatch(s)
	if m == nil {
		return v, false
	}
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, true
}

// checkServer reports a wrong url, a rejected token and a server that is too old, each with the attribute to fix.
// A server whose version is not a release number ("dev") is accepted.
func checkServer(ctx context.Context, c *client) (attrName string, err error) {
	health, err := c.do(ctx, "GET", "/healthz", nil, 0)
	if err != nil {
		return "url", fmt.Errorf("cannot reach cloudipam at %s: %w", c.url, err)
	}
	if _, err := c.do(ctx, "GET", "/v1/auth/me", nil, 0); err != nil {
		if hasStatus(err, 401, 403) {
			return "token", fmt.Errorf("the server rejected the token: %w", err)
		}
		return "url", fmt.Errorf("cannot check the token at %s: %w", c.url, err)
	}
	s, _ := health["version"].(string)
	if v, ok := parseVersion(s); ok && (v[0] < minServerVersion[0] || v[0] == minServerVersion[0] &&
		(v[1] < minServerVersion[1] || v[1] == minServerVersion[1] && v[2] < minServerVersion[2])) {
		return "url", fmt.Errorf("cloudipam %s is older than the minimum %d.%d.%d this provider needs", s,
			minServerVersion[0], minServerVersion[1], minServerVersion[2])
	}
	return "", nil
}
