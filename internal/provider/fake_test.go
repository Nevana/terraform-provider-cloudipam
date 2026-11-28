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

// fakeIPAM is a small in-memory cloud-ipam for tests that must run without a server. It implements the generic
// create/read/patch/delete endpoints of every spec with If-Match checks, plus next-available and lookup, and
// records every request.
type fakeIPAM struct {
	delay time.Duration // answered after this long, to test timeouts
	mu    sync.Mutex
	objs  map[string]map[string]any
	reqs  []fakeReq
	next  int
}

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
	t.Setenv("CLOUD_IPAM_URL", srv.URL)
	t.Setenv("CLOUD_IPAM_TOKEN", "ipam_t_fake")
	return f
}

func (f *fakeIPAM) create(s spec, parent string, body map[string]any) map[string]any {
	f.next++
	o := map[string]any{"_type": s.typeName, "id": fmt.Sprintf("id-%d", f.next), "revision": 1, "description": "", "labels": map[string]any{}}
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
