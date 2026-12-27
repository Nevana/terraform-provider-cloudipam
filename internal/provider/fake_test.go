package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeIPAM is a small in-memory cloudipam for tests that must run without a server. It implements the generic
// create/read/patch/delete endpoints of every spec with If-Match checks, plus next-available and lookup, and
// records every request.
type fakeIPAM struct {
	delay time.Duration // answered after this long, to test timeouts
	mu    sync.Mutex
	objs  map[string]map[string]any
	reqs  []fakeReq
	next  int
	// readable makes the server answer like it does to a token that is not a super admin: 403 for a missing object, and
	// readable tells test-permissions on which parents (kind and id) the token may read. nil means super admin.
	readable map[string]bool
}

// fakeID is the nth id: the provider refuses ids that are not UUIDs.
func fakeID(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

type fakeReq struct {
	Method, URI, IfMatch string
	Body                 map[string]any
}

type route struct {
	re     *regexp.Regexp
	create bool
	spec   spec
}

// newFake starts the server and points the provider at it through the environment.
func newFake(t *testing.T) *fakeIPAM {
	t.Helper()
	f := &fakeIPAM{objs: map[string]map[string]any{}}
	var routes []route
	for _, s := range specs {
		routes = append(routes,
			route{re: regexp.MustCompile("^" + strings.ReplaceAll(s.createPath, "%s", "([^/]+)") + "$"), create: true, spec: s},
			route{re: regexp.MustCompile("^" + strings.ReplaceAll(s.itemPath, "%s", "([^/]+)") + "$"), spec: s})
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(f.delay)
		f.mu.Lock()
		defer f.mu.Unlock()
		var body map[string]any
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&body)
		}
		f.reqs = append(f.reqs, fakeReq{r.Method, r.URL.RequestURI(), r.Header.Get("If-Match"), body})
		reply := func(code int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			if v != nil {
				_ = json.NewEncoder(w).Encode(v)
			}
		}
		switch p := r.URL.Path; {
		case p == "/v1/settings":
			f.settings(r, body, reply)
			return
		case p == "/v1/iam/test-permissions":
			res := body["resource"].(map[string]any)
			granted := []any{}
			if id, _ := res["id"].(string); f.readable[res["kind"].(string)+id] {
				granted = body["permissions"].([]any)
			}
			reply(200, map[string]any{"permissions": granted})
			return
		case strings.HasPrefix(p, "/v1/iam/"):
			f.iam(r, body, reply)
			return
		case p == "/healthz":
			reply(200, map[string]any{"status": "ok", "version": "dev"})
			return
		case p == "/v1/auth/me":
			reply(200, map[string]any{"email": "test@example.com"})
			return
		case strings.HasSuffix(p, "/next-available"):
			pl, _ := strconv.Atoi(r.URL.Query().Get("prefix_length"))
			n, _ := strconv.Atoi(r.URL.Query().Get("count"))
			var c []string
			for i := 0; i < n; i++ {
				c = append(c, fmt.Sprintf("10.%d.0.0/%d", i, pl))
			}
			reply(200, map[string]any{"candidates": c})
			return
		case p == "/v1/lookup":
			if r.URL.Query().Get("q") == "nothing" {
				reply(200, map[string]any{"matches": []any{map[string]any{"path": []any{}}}})
				return
			}
			reply(200, map[string]any{"matches": []any{map[string]any{"path": []any{
				map[string]any{"kind": "org", "id": "o1", "name": "acme"},
				map[string]any{"kind": "subnetwork", "id": "n1", "name": "app", "cidr": "10.0.0.0/24"},
			}}}})
			return
		}
		for _, rt := range routes {
			m := rt.re.FindStringSubmatch(r.URL.Path)
			if m == nil {
				continue
			}
			switch {
			case rt.create && r.Method == "GET": // list the children of one parent
				var items []any
				for _, o := range f.objs {
					if o["_type"] == rt.spec.typeName && (rt.spec.parent == "" || o[rt.spec.parent] == m[1]) {
						items = append(items, o)
					}
				}
				reply(200, map[string]any{"items": items})
			case rt.create && r.Method == "POST" && body["name"] == "refused":
				reply(422, map[string]any{"title": "Request failed validation", "detail": "request failed validation", "code": "VALIDATION_FAILED",
					"errors": []any{map[string]any{"field": "labels.team", "message": "is not allowed"}}})
			case rt.create && r.Method == "POST":
				parent := ""
				if len(m) > 1 {
					parent = m[1]
				}
				reply(201, f.create(rt.spec, parent, body))
			case !rt.create:
				f.item(r, rt.spec, m[1], body, reply)
			default:
				reply(405, nil)
			}
			return
		}
		reply(404, map[string]any{"detail": "no route " + r.URL.Path})
	}))
	t.Cleanup(srv.Close)
	t.Setenv("CLOUDIPAM_URL", srv.URL)
	t.Setenv("CLOUDIPAM_TOKEN", "ipam_t_fake")
	return f
}

func (f *fakeIPAM) create(s spec, parent string, body map[string]any) map[string]any {
	f.next++
	o := map[string]any{"_type": s.typeName, "id": fakeID(f.next), "revision": 1, "description": "", "labels": map[string]any{}}
	if s.parent != "" {
		o[s.parent] = parent
	}
	for _, fl := range s.fields {
		if fl.kind == kBool {
			o[fl.name] = false
		}
	}
	for k, v := range body {
		if k != "prefix_length" {
			o[k] = v
		}
	}
	if _, ok := o["name"]; !ok {
		o["name"] = fmt.Sprintf("auto-%d", f.next)
	}
	if _, ok := o["cidr"]; !ok {
		o["cidr"] = fmt.Sprintf("10.%d.0.0/%v", f.next, body["prefix_length"])
	}
	key := o["id"].(string)
	if s.idField != "" { // catalog entries are identified by their slug and have no id
		key = o[s.idField].(string)
		delete(o, "id")
		o["sort_order"], o["reserved_ips_per_subnet"] = float64(100), float64(0)
		for k, v := range body {
			o[k] = v
		}
		if _, ok := body["enabled"]; !ok && s.typeName == "hyperscaler" {
			o["enabled"] = true
		}
	}
	f.objs[key] = o
	return o
}

func (f *fakeIPAM) item(r *http.Request, s spec, id string, body map[string]any, reply func(int, any)) {
	o, ok := f.objs[id]
	if !ok {
		if f.readable != nil {
			reply(403, map[string]any{"title": "Permission denied", "code": "PERMISSION_DENIED"})
			return
		}
		reply(404, map[string]any{"detail": "not found"})
		return
	}
	if r.Method != "GET" && r.Header.Get("If-Match") != fmt.Sprintf(`"%d"`, o["revision"]) {
		reply(412, map[string]any{"detail": "stale"})
		return
	}
	switch r.Method {
	case "GET":
		reply(200, o)
	case "PATCH":
		for k, v := range body {
			if v == nil {
				delete(o, k)
			} else {
				o[k] = v
			}
		}
		o["revision"] = o["revision"].(int) + 1
		reply(200, o)
	case "DELETE":
		delete(f.objs, id)
		reply(204, nil)
	default:
		reply(405, nil)
	}
}

// touch changes an object behind Terraform's back (a second user's edit).
func (f *fakeIPAM) touch(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objs[id]["revision"] = f.objs[id]["revision"].(int) + 1
}

// remove deletes an object behind Terraform's back.
func (f *fakeIPAM) remove(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objs, id)
}

// requests returns the recorded requests of one method whose URI starts with prefix.
func (f *fakeIPAM) requests(method, prefix string) []fakeReq {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []fakeReq
	for _, r := range f.reqs {
		if r.Method == method && strings.HasPrefix(r.URI, prefix) {
			out = append(out, r)
		}
	}
	return out
}

// iam serves the access-control endpoints the provider uses: roles by name, groups, service accounts and tokens.
// Objects live in f.objs under "role:<name>", "group:<id>", "sa:<id>" and "token:<id>".
func (f *fakeIPAM) iam(r *http.Request, body map[string]any, reply func(int, any)) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/iam/"), "/") // roles | roles/custom.x | service-accounts/<id>/tokens/<tid>
	kind := map[string]string{"roles": "role", "groups": "group", "service-accounts": "sa", "identity-providers": "idp"}[parts[0]]
	if kind == "" {
		reply(404, nil)
		return
	}
	f.next++
	if len(parts) >= 3 && parts[2] == "tokens" {
		sa := f.objs["sa:"+parts[1]]
		switch {
		case sa == nil:
			reply(404, nil)
		case len(parts) == 3 && r.Method == "POST":
			id := fakeID(f.next)
			o := map[string]any{"id": id, "name": body["name"], "expires_at": "2030-01-01T00:00:00Z", "sa": parts[1]}
			f.objs["token:"+id] = o
			out := map[string]any{"id": id, "name": body["name"], "expires_at": o["expires_at"], "token": "ipam_t_secret" + id}
			reply(201, out)
		case len(parts) == 3 && r.Method == "GET":
			var items []any
			for k, o := range f.objs {
				if strings.HasPrefix(k, "token:") && o["sa"] == parts[1] {
					items = append(items, o)
				}
			}
			reply(200, map[string]any{"items": items})
		case len(parts) == 4 && r.Method == "DELETE":
			delete(f.objs, "token:"+parts[3])
			reply(204, nil)
		default:
			reply(405, nil)
		}
		return
	}
	switch {
	case len(parts) == 1 && r.Method == "POST":
		o := map[string]any{"revision": 1.0}
		for k, v := range body {
			o[k] = v
		}
		key := fakeID(f.next)
		switch kind {
		case "role":
			key = fmt.Sprint(body["name"])
			o["id"], o["builtin"] = "roles/custom."+key, false
			delete(o, "name")
		case "group":
			o["id"] = key
			o["members"] = groupMembers(body["members"], nil)
		case "sa":
			o["id"], o["disabled"] = key, false
		case "idp":
			key = fmt.Sprint(body["id"])
			o["redirect_uri"], o["secret_configured"] = "https://ipam.test/auth/"+key, true
			o["allowed_domains"] = orEmpty(body["allowed_domains"])
		}
		f.objs[kind+":"+key] = o
		reply(201, o)
	case len(parts) >= 2:
		key := strings.TrimPrefix(strings.TrimPrefix(parts[1], "roles/"), "custom.")
		o := f.objs[kind+":"+key]
		if o == nil {
			reply(404, map[string]any{"detail": "not found"})
			return
		}
		switch r.Method {
		case "GET":
			reply(200, o)
		case "PATCH":
			if (kind == "sa" || kind == "idp") && r.Header.Get("If-Match") != fmt.Sprintf(`"%d"`, int(o["revision"].(float64))) {
				reply(412, nil)
				return
			}
			for k, v := range body {
				if k == "members" {
					o[k] = groupMembers(v, o[k])
				} else {
					o[k] = v
				}
			}
			o["revision"] = o["revision"].(float64) + 1
			reply(200, o)
		case "DELETE":
			delete(f.objs, kind+":"+key)
			reply(204, nil)
		}
	default:
		reply(405, nil)
	}
}

// groupMembers replaces the manual members and keeps one member synced from an identity provider.
func groupMembers(manual, _ any) []any {
	out := []any{map[string]any{"user_id": "synced-user", "source": "idp"}}
	for _, id := range manual.([]any) {
		out = append(out, map[string]any{"user_id": id, "source": "manual"})
	}
	return out
}

func orEmpty(v any) any {
	if v == nil {
		return []any{}
	}
	return v
}

// settings serves the single settings object; PATCH needs the current revision as If-Match.
func (f *fakeIPAM) settings(r *http.Request, body map[string]any, reply func(int, any)) {
	o := f.objs["settings"]
	if o == nil {
		o = map[string]any{"revision": 1.0, "audit_retention_days": 400.0, "protect_new_blocks": true, "elastic_index": "cloudipam-audit",
			"alertmanager_url": nil, "splunk_index": nil, "dashboard_default_layout": nil}
		f.objs["settings"] = o
	}
	if r.Method == "PATCH" {
		if r.Header.Get("If-Match") != fmt.Sprintf(`"%d"`, int(o["revision"].(float64))) {
			reply(412, nil)
			return
		}
		for k, v := range body {
			o[k] = v
		}
		o["revision"] = o["revision"].(float64) + 1
	}
	reply(200, o)
}
