package api

import (
	"encoding/json"
	"maps"
	"net/http"
	"testing"
)

func (e *itemsEnv) preferences(t *testing.T, token string) map[string]string {
	t.Helper()
	var out map[string]string
	rec := e.get("/v1/preferences", "Bearer "+token)
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("preferences = %d %s", rec.Code, rec.Body)
	}
	return out
}

func TestPreferences(t *testing.T) {
	env := newItemsEnv(t)
	defaults := map[string]string{"theme": "system", "contrast": "system", "density": "system", "motion": "system", "sidebar": "start", "language": "system", "week_start": "system", "time_format": "system"}
	if got := env.preferences(t, env.token); !maps.Equal(got, defaults) {
		t.Fatalf("defaults = %v", got)
	}
	decodeResult(t, env.send(t, "setPreferences", map[string]any{"preferences": map[string]string{"theme": "dark", "language": "de-AT"}}))
	ev := env.lastEvent(t, "preferences.changed")
	var payload struct{ Preferences map[string]string }
	if err := json.Unmarshal(ev.Payload, &payload); err != nil || payload.Preferences["theme"] != "dark" || payload.Preferences["density"] != "system" {
		t.Fatalf("payload = %s", ev.Payload)
	}
	// Only the given keys change; system resets one.
	decodeResult(t, env.send(t, "setPreferences", map[string]any{"preferences": map[string]string{"density": "compact", "motion": "reduced", "sidebar": "end", "language": "system", "week_start": "sunday", "time_format": "24h"}}))
	want := map[string]string{"theme": "dark", "contrast": "system", "density": "compact", "motion": "reduced", "sidebar": "end", "language": "system", "week_start": "sunday", "time_format": "24h"}
	if got := env.preferences(t, env.token); !maps.Equal(got, want) {
		t.Fatalf("after = %v", got)
	}
	// The snapshot carries them too.
	var snap struct{ Preferences map[string]string }
	_ = json.Unmarshal(env.get("/v1/sync/snapshot?scope="+newProject, "Bearer "+env.token).Body.Bytes(), &snap)
	if !maps.Equal(snap.Preferences, want) {
		t.Fatalf("snapshot = %v", snap.Preferences)
	}
	// A change to the same values emits nothing.
	before := env.lastEvent(t, "preferences.changed").Seq
	decodeResult(t, env.send(t, "setPreferences", map[string]any{"preferences": map[string]string{"theme": "dark"}}))
	if env.lastEvent(t, "preferences.changed").Seq != before {
		t.Fatal("unchanged preferences emitted an event")
	}
	for name, prefs := range map[string]map[string]any{
		"unknown key":    {"font": "serif"},
		"unknown value":  {"theme": "sepia"},
		"bad language":   {"language": "english please"},
		"bad week start": {"week_start": "tuesday"},
		"bad clock":      {"time_format": "13h"},
		"empty":          {},
	} {
		t.Run(name, func(t *testing.T) {
			assertProblem(t, env.send(t, "setPreferences", map[string]any{"preferences": prefs}), 400, "mutation.args_invalid")
		})
	}
	// Someone else keeps their own defaults.
	if got := env.preferences(t, env.colleague(t)); !maps.Equal(got, defaults) {
		t.Fatalf("colleague = %v", got)
	}
	// Agents have no preferences.
	agent := env.issue(t, testAgentID, testHumanID, "items:read")
	assertProblem(t, env.get("/v1/preferences", "Bearer "+agent), 403, "permission.denied")
}
