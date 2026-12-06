package spec

import (
	"errors"
	"slices"
	"testing"
)

func TestMutations_CoverEveryMutationName(t *testing.T) {
	cat, err := Mutations()
	if err != nil {
		t.Fatal(err)
	}
	// Every name in the MutationName enum has a declaration.
	for _, name := range []string{"createItem", "setStatus", "addComment", "createProject", "approveProposal", "createAgent"} {
		m, ok := cat.Lookup(name)
		if !ok {
			t.Fatalf("%s missing from the catalogue", name)
		}
		if !m.SupportsVersion(1) || len(m.Events) == 0 {
			t.Fatalf("%s = %+v", name, m)
		}
	}
	if len(cat.Names()) < 30 {
		t.Fatalf("only %d mutations: %v", len(cat.Names()), cat.Names())
	}
	set, _ := cat.Lookup("setStatus")
	if !slices.Equal(set.Scopes, []string{"items:write"}) || set.Risk != "high" || set.Commutative || set.SupportsVersion(2) {
		t.Fatalf("setStatus = %+v", set)
	}
	if _, ok := cat.Lookup("dropTable"); ok {
		t.Fatal("unknown mutation found")
	}
}

func TestValidateArgs(t *testing.T) {
	cat, err := Mutations()
	if err != nil {
		t.Fatal(err)
	}
	set, _ := cat.Lookup("setStatus")
	tests := []struct {
		name, args string
		field      string // "" with valid true means valid
		valid      bool
	}{
		{"valid", `{"item_id":"0193a5e0-0000-7000-8000-000000000001","status_id":"0193a5e0-0000-7000-8000-000000000002"}`, "", true},
		{"missing field", `{"item_id":"0193a5e0-0000-7000-8000-000000000001"}`, "/status_id", false},
		{"not a uuid", `{"item_id":"x","status_id":"0193a5e0-0000-7000-8000-000000000002"}`, "/item_id", false},
		{"wrong type", `{"item_id":1,"status_id":"0193a5e0-0000-7000-8000-000000000002"}`, "/item_id", false},
		{"unknown field", `{"item_id":"0193a5e0-0000-7000-8000-000000000001","status_id":"0193a5e0-0000-7000-8000-000000000002","zz":1,"extra":2}`, "/extra", false},
		{"not an object", `[]`, "", false},
		{"not json", `{`, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := set.ValidateArgs([]byte(tt.args))
			if tt.valid {
				if err != nil {
					t.Fatalf("ValidateArgs: %v", err)
				}
				return
			}
			var ae *ArgsError
			if !errors.As(err, &ae) {
				t.Fatalf("ValidateArgs error = %v, want *ArgsError", err)
			}
			if ae.Field != tt.field {
				t.Fatalf("field = %q, want %q", ae.Field, tt.field)
			}
		})
	}
}

func TestMutations_MarkConfiguration(t *testing.T) {
	cat, err := Mutations()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		want *Config
	}{
		{"createStatus", &Config{Kind: "status", Op: "create", Reversible: true}},
		{"deleteStatus", &Config{Kind: "status", Op: "delete", Reversible: false}},
		{"addProjectMember", &Config{Kind: "project", Op: "member", Reversible: true}},
		{"updateView", &Config{Kind: "view", Op: "update", Reversible: true}},
		{"setStatus", nil},
		{"createItem", nil},
		{"inviteMember", nil},
		{"setPreferences", nil},
	}
	for _, tt := range tests {
		m, _ := cat.Lookup(tt.name)
		if (m.Config == nil) != (tt.want == nil) || (m.Config != nil && *m.Config != *tt.want) {
			t.Errorf("%s config = %+v, want %+v", tt.name, m.Config, tt.want)
		}
	}
	// Every configured kind can be created, so a change set can build it
	// from nothing, and only configuration scopes change configuration.
	creates := map[string]bool{}
	for _, name := range cat.Names() {
		m, _ := cat.Lookup(name)
		if m.Config == nil {
			continue
		}
		if m.Config.Op == "create" {
			creates[m.Config.Kind] = true
		}
		if !slices.Contains(m.Scopes, "projects:write") {
			t.Errorf("%s changes configuration without projects:write: %v", name, m.Scopes)
		}
	}
	for _, name := range cat.Names() {
		// Workspace settings exist once per workspace and are only updated.
		if m, _ := cat.Lookup(name); m.Config != nil && !creates[m.Config.Kind] && m.Config.Kind != "settings" {
			t.Errorf("%s configures %s, which no mutation creates", name, m.Config.Kind)
		}
	}
}
