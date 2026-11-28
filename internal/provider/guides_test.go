package provider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// Every example the guides include must be valid configuration: it plans against the fake server.
func TestGuideExamplesPlan(t *testing.T) {
	files, err := filepath.Glob("../../examples/guides/*.tf")
	if err != nil || len(files) == 0 {
		t.Fatalf("no guide examples found: %v", err)
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			newFake(t)
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			// The harness supplies the provider and its settings: plan only what follows the provider setup.
			cfg := string(b)
			if i := strings.Index(cfg, `resource "`); i > 0 {
				cfg = cfg[i:]
			}
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps:                    []resource.TestStep{{Config: cfg, PlanOnly: true, ExpectNonEmptyPlan: true}},
			})
		})
	}
}
