package provider

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// policyOf serves /v1/iam/policy. Policies live in f.objs under "policy:<kind>/<id>". The number of conflicts makes the
// next writes fail with 412, after another writer added a viewer.
func (f *fakeIPAM) policyOf(r *http.Request, body map[string]any, reply func(int, any)) {
	kind, id := r.URL.Query().Get("resource_kind"), r.URL.Query().Get("resource_id")
	if r.Method == "PUT" {
		res := body["resource"].(map[string]any)
		kind = res["kind"].(string)
		id, _ = res["id"].(string)
	}
	key := "policy:" + kind + "/" + id
	if _, ok := f.objs[id]; !ok && kind != "root" {
		if f.readable != nil {
			reply(403, map[string]any{"title": "Permission denied", "code": "PERMISSION_DENIED"})
		} else {
			reply(404, nil)
		}
		return
	}
	bindings := []any{}
	if o := f.objs[key]; o != nil {
		bindings = o["bindings"].([]any)
	}
	etag := func() string {
		b, _ := json.Marshal(bindings)
		return fmt.Sprintf("%x", sha256.Sum256(b))[:16]
	}
	if r.Method == "PUT" {
		if f.conflicts > 0 {
			f.conflicts--
			bindings = append(bindings, map[string]any{"role": "roles/ipam.viewer", "members": []any{map[string]any{"type": "user", "id": fakeID(900 + f.conflicts)}}})
			f.objs[key] = map[string]any{"bindings": bindings}
		}
		if body["etag"] != etag() {
			reply(412, nil)
			return
		}
		bindings = body["bindings"].([]any)
		f.objs[key] = map[string]any{"bindings": bindings}
	}
	reply(200, map[string]any{"etag": etag(), "bindings": bindings, "inherited": []any{}})
}

// page answers with one item per page, so that a reader which ignores next_cursor is caught.
func page(r *http.Request, items []map[string]any, reply func(int, any)) {
	i := 0
	_, _ = fmt.Sscan(r.URL.Query().Get("cursor"), &i)
	out := map[string]any{"items": []any{}, "next_cursor": nil}
	if i < len(items) {
		out["items"] = []any{items[i]}
	}
	if i+1 < len(items) {
		out["next_cursor"] = fmt.Sprint(i + 1)
	}
	reply(200, out)
}

// all returns the objects whose key starts with prefix, sorted by key.
func (f *fakeIPAM) all(prefix string) []map[string]any {
	var keys []string
	for k := range f.objs {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	var out []map[string]any
	for _, k := range keys {
		out = append(out, f.objs[k])
	}
	return out
}
