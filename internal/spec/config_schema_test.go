package spec

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestConfigSchema(t *testing.T) {
	raw, err := ConfigSchema()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"$ref"`) || strings.Contains(string(raw), `"x-meadowboard`) {
		t.Fatal("the schema must be self-contained, without references or extensions")
	}
	var doc struct {
		SpecsVersion string `json:"specs_version"`
		Kinds        []struct {
			Kind         string
			EntitySchema map[string]any `json:"entity_schema"`
			Mutations    []struct {
				Name, Op   string
				Reversible bool
				ArgsSchema map[string]any `json:"args_schema"`
			}
		}
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SpecsVersion == "" {
		t.Fatal("no specs version")
	}
	var kinds []string
	seen := map[string]bool{}
	for _, k := range doc.Kinds {
		kinds = append(kinds, k.Kind)
		// Every kind starts with its create, except the settings, which
		// always exist.
		first := "create"
		if k.Kind == "settings" {
			first = "update"
		}
		if k.EntitySchema["type"] != "object" || len(k.Mutations) == 0 || k.Mutations[0].Op != first {
			t.Errorf("%s: entity %v, mutations %+v", k.Kind, k.EntitySchema["type"], k.Mutations)
		}
		for _, m := range k.Mutations {
			seen[m.Name] = true
			if m.ArgsSchema["type"] != "object" {
				t.Errorf("%s: args schema %v", m.Name, m.ArgsSchema)
			}
		}
	}
	if got := strings.Join(kinds, ","); got != "project,team,status,label,cycle,release,field,view,automation,item_template,intake,initiative,settings" {
		t.Fatalf("kinds = %s", got)
	}
	// Every configuration mutation is listed, and nothing else.
	cat, _ := Mutations()
	for _, name := range cat.Names() {
		m, _ := cat.Lookup(name)
		if (m.Config != nil) != seen[name] {
			t.Errorf("%s: configuration %v, listed %v", name, m.Config != nil, seen[name])
		}
	}
}
