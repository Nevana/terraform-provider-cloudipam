package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// To a token that is not a super admin the server answers 403 for a missing object. A token that may read the parent
// still gets a plan that creates the object again; one that may not gets an error and keeps its state.
func TestUnitDeletedWithoutSuperAdmin(t *testing.T) {
	f := newFake(t)
	var ids [5]string
	cfg := unitConfig(5, "", "")
	remember := func(s *terraform.State) error {
		for i, l := range unitLevels {
			ids[i] = s.RootModule().Resources[l.addr].Primary.ID
		}
		return nil
	}
	creates := func(addrs ...string) resource.ConfigPlanChecks {
		var c []plancheck.PlanCheck
		for _, a := range addrs {
			c = append(c, plancheck.ExpectResourceAction(a, plancheck.ResourceActionCreate))
		}
		return resource.ConfigPlanChecks{PreApply: c}
	}
	steps := []resource.TestStep{{Config: cfg, Check: remember}}
	kinds := []string{"root", "org", "block", "stage", "subnetwork"}
	// Each level is deleted together with everything below it, as the server does.
	for i := 4; i >= 0; i-- {
		var gone []string
		for _, l := range unitLevels[i:] {
			gone = append(gone, l.addr)
		}
		steps = append(steps, resource.TestStep{Config: cfg, ConfigPlanChecks: creates(gone...), Check: remember, PreConfig: func() {
			parent := kinds[i]
			if i > 0 {
				parent += ids[i-1]
			}
			f.mu.Lock()
			f.readable = map[string]bool{parent: true}
			f.mu.Unlock()
			for _, id := range ids[i:] {
				f.remove(id)
			}
		}})
	}
	steps = append(steps,
		resource.TestStep{Config: cfg, PreConfig: func() {
			f.mu.Lock()
			f.readable = map[string]bool{}
			f.mu.Unlock()
			f.remove(ids[4])
		}, ExpectError: regexp.MustCompile(`(?s)Read failed.*403 PERMISSION_DENIED.*was deleted, or the\s+token lost its access`)},
		resource.TestStep{Config: cfg, PreConfig: func() {
			f.mu.Lock()
			f.readable = nil
			f.mu.Unlock()
		}})
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: steps})
}

// The same against a real server, with a service account that is editor of one org.
func TestAccDeletedWithoutSuperAdmin(t *testing.T) {
	acc(t)
	ctx := context.Background()
	admin := newClient(os.Getenv("CLOUDIPAM_URL"), os.Getenv("CLOUDIPAM_TOKEN"), "test", nil)
	call := func(method, p string, body any) map[string]any {
		t.Helper()
		out, err := admin.do(ctx, method, p, body, 0)
		if err != nil {
			t.Fatalf("%s %s: %v", method, p, err)
		}
		return out
	}
	name := testOrgName("editor")
	org := call("POST", "/v1/orgs", map[string]any{"name": name, "hyperscaler": "aws"})["id"].(string)
	t.Cleanup(func() { _, _ = admin.do(ctx, "DELETE", "/v1/orgs/"+org+"?recursive=true", nil, 0) })
	sa := call("POST", "/v1/iam/service-accounts", map[string]any{"name": "sa-" + name})["id"].(string)
	t.Cleanup(func() { _, _ = admin.do(ctx, "DELETE", "/v1/iam/service-accounts/"+sa, nil, 0) })
	call("PUT", "/v1/iam/policy", map[string]any{"resource": map[string]any{"kind": "org", "id": org}, "bindings": []any{
		map[string]any{"role": "roles/ipam.editor", "members": []any{map[string]any{"type": "serviceAccount", "id": sa}}}}})
	t.Setenv("CLOUDIPAM_TOKEN", call("POST", "/v1/iam/service-accounts/"+sa+"/tokens", map[string]any{"name": "test"})["token"].(string))

	cfg := `
resource "cloudipam_block" "b" {
  org_id              = "` + org + `"
  name                = "main"
  cidr                = "10.0.0.0/8"
  deletion_protection = false
  recursive_delete    = true
}
resource "cloudipam_stage" "s" {
  block_id   = cloudipam_block.b.id
  stage_type = "prod"
  cidr       = "10.0.0.0/16"
}
resource "cloudipam_subnetwork" "n" {
  stage_id      = cloudipam_stage.s.id
  name          = "app"
  subnet_type   = "internal"
  prefix_length = 24
}`
	ids := map[string]string{}
	remember := func(s *terraform.State) error {
		for a, r := range s.RootModule().Resources {
			ids[a] = r.Primary.ID
		}
		return nil
	}
	create := func(addrs ...string) resource.ConfigPlanChecks {
		var c []plancheck.PlanCheck
		for _, a := range addrs {
			c = append(c, plancheck.ExpectResourceAction(a, plancheck.ResourceActionCreate))
		}
		return resource.ConfigPlanChecks{PreApply: c}
	}
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{
		{Config: cfg, Check: remember},
		{PreConfig: func() { call("DELETE", "/v1/subnetworks/"+ids["cloudipam_subnetwork.n"], nil) },
			Config: cfg, ConfigPlanChecks: create("cloudipam_subnetwork.n"), Check: remember},
		{PreConfig: func() { call("DELETE", "/v1/blocks/"+ids["cloudipam_block.b"]+"?recursive=true", nil) },
			Config: cfg, ConfigPlanChecks: create("cloudipam_block.b", "cloudipam_stage.s", "cloudipam_subnetwork.n"), Check: remember},
		// The destroy at the end finds the subnetwork gone.
		{Config: cfg, Check: func(*terraform.State) error {
			call("DELETE", "/v1/subnetworks/"+ids["cloudipam_subnetwork.n"], nil)
			return nil
		}, ExpectNonEmptyPlan: true},
	}})
}

// The service account is in the state even when disabling it fails, so the next apply finishes the job.
func TestUnitServiceAccountDisableFails(t *testing.T) {
	broken := true
	objs := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o := map[string]any{"id": fakeID(1), "name": "sa-ci", "disabled": !broken, "revision": 1, "version": "dev"}
		switch {
		case r.Method == "POST":
			objs++
			o["disabled"] = false
		case r.Method == "PATCH" && broken:
			w.WriteHeader(500)
			return
		case r.Method == "DELETE":
			objs--
			w.WriteHeader(204)
			return
		}
		_ = json.NewEncoder(w).Encode(o)
	}))
	defer srv.Close()
	t.Setenv("CLOUDIPAM_URL", srv.URL)
	t.Setenv("CLOUDIPAM_TOKEN", "ipam_t_fake")
	cfg := `
resource "cloudipam_service_account" "sa" {
  name     = "sa-ci"
  disabled = true
}`
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{
		{Config: cfg, ExpectError: regexp.MustCompile(`created but could not be\s+disabled`)},
		{PreConfig: func() { broken = false }, Config: cfg, Check: resource.TestCheckResourceAttr("cloudipam_service_account.sa", "disabled", "true")},
	}})
	if objs != 0 {
		t.Errorf("%d service accounts left on the server", objs)
	}
}
