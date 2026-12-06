package api

import (
	"testing"
)

func TestConfigVersion_CountsConfigurationChanges(t *testing.T) {
	env := newItemsEnv(t) // creating its project is the first change
	version := func() int64 {
		t.Helper()
		v, err := env.db.ConfigVersion(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	start := version()
	if start != 1 {
		t.Fatalf("after createProject: version = %d, want 1", start)
	}
	const label = "0193a5e0-0000-7000-8000-00000000c911"
	tests := []struct {
		name     string
		mutation string
		args     map[string]any
		bumps    bool
	}{
		{"a configuration change", "createLabel", map[string]any{"label_id": label, "project_id": newProject, "name": "Bug", "color": "red"}, true},
		{"another one", "updateLabel", map[string]any{"label_id": label, "fields": map[string]any{"name": "Defect"}}, true},
		{"a change that changes nothing", "updateLabel", map[string]any{"label_id": label, "fields": map[string]any{"name": "Defect"}}, false},
		{"an item change", "createItem", map[string]any{"item_id": "0193a5e0-0000-7000-8000-00000000c912", "project_id": newProject, "title": "Fix it"}, false},
		{"a personal setting", "setPreferences", map[string]any{"preferences": map[string]any{"theme": "dark"}}, false},
	}
	for _, tt := range tests {
		before := version()
		decodeResult(t, env.send(t, tt.mutation, tt.args))
		if got := version() - before; (got == 1) != tt.bumps || got > 1 {
			t.Errorf("%s: version went up by %d", tt.name, got)
		}
	}
	if got := env.config(t, env.token).ConfigVersion; got != version() {
		t.Fatalf("GET /v1/config version = %d, want %d", got, version())
	}
	// A rejected change doesn't count.
	before := version()
	env.send(t, "createLabel", map[string]any{"label_id": "0193a5e0-0000-7000-8000-00000000c913", "project_id": newProject, "name": "Defect", "color": "red"})
	if version() != before {
		t.Fatal("a rejected change was counted")
	}
}
