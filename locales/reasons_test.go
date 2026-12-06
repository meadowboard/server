package locales

import (
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	server "github.com/meadowboard/server"
)

// commonReasons are the reason keys every mutation can return, listed in
// specs/mutations/README.md under "Rejections". The <kind>.not_found keys are
// expanded for every kind.
var commonReasons = []string{
	"mutation.unknown",
	"mutation.version_unsupported",
	"mutation.args_invalid",
	"mutation.id_conflict",
	"mutation.too_old",
	"permission.scope_missing",
	"permission.denied",
	"project.archived",
}

// runReasons are the reasons an automation run fails with, which clients
// show from last_failure (specs/automations.md, Failures).
var runReasons = []string{
	"automation.run_as_not_allowed",
	"automation.agent_disabled",
	"automation.gave_up",
	"automation.action_not_applied",
}

var notFoundKinds = []string{"item", "project", "status", "label", "cycle", "comment", "attachment", "proposal"}

// TestCatalog_HasEveryMutationReason checks that every reason_key a mutation
// can return has an English message, so a rejection is never shown as a raw
// key.
func TestCatalog_HasEveryMutationReason(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	keys := mutationReasons(t)
	keys = append(keys, commonReasons...)
	keys = append(keys, runReasons...)
	for _, kind := range notFoundKinds {
		keys = append(keys, kind+".not_found")
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !c.Has(k) {
			t.Errorf("locales/en.json has no message for reason %q", k)
		}
	}
}

// mutationReasons returns the reason keys listed in x-meadowboard-mutation
// in specs/openapi/v1.yaml.
func mutationReasons(t *testing.T) []string {
	t.Helper()
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Ext *struct {
					Reasons *map[string]int `yaml:"reasons"`
				} `yaml:"x-meadowboard-mutation"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(server.OpenAPI, &doc); err != nil {
		t.Fatalf("parse specs/openapi/v1.yaml: %v", err)
	}
	seen := map[string]bool{}
	var keys []string
	for name, s := range doc.Components.Schemas {
		if s.Ext == nil {
			continue
		}
		// Every mutation must declare its reasons. The map may be empty
		// when the mutation can only fail with the common reasons.
		if s.Ext.Reasons == nil {
			t.Errorf("%s: x-meadowboard-mutation has no reasons map", name)
			continue
		}
		for k, status := range *s.Ext.Reasons {
			if !strings.Contains(k, ".") {
				t.Errorf("%s: reason %q has no namespace", name, k)
			}
			switch status {
			case 400, 403, 404, 422:
			default:
				t.Errorf("%s: reason %q has HTTP status %d, want 400, 403, 404 or 422", name, k, status)
			}
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
	}
	if len(keys) == 0 {
		t.Fatal("found no mutation reasons in specs/openapi/v1.yaml")
	}
	return keys
}
