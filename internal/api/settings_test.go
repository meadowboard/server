package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

func TestWorkspaceSettings(t *testing.T) {
	env := newItemsEnv(t)
	if s := env.config(t, env.token).Settings; s.DefaultLocale != "en" || s.Timezone != "UTC" || s.WeekStartsOn != "monday" || s.Version != 1 {
		t.Fatalf("defaults = %+v", s)
	}
	// Members may not change them.
	assertProblem(t, env.send(t, "updateWorkspaceSettings", map[string]any{"fields": map[string]any{"timezone": "Europe/Prague"}}), http.StatusForbidden, "permission.denied")
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}

	tests := []struct {
		name   string
		fields map[string]any
		detail string
	}{
		{"an unknown time zone", map[string]any{"timezone": "Mars/Olympus"}, "/fields/timezone"},
		{"the server's local zone", map[string]any{"timezone": "Local"}, "/fields/timezone"},
		{"a malformed language", map[string]any{"default_locale": "EN_us"}, "/fields/default_locale"},
		{"an unknown first day", map[string]any{"week_starts_on": "friday"}, "/fields/week_starts_on"},
	}
	for _, tt := range tests {
		rec := env.send(t, "updateWorkspaceSettings", map[string]any{"fields": tt.fields})
		assertProblem(t, rec, http.StatusBadRequest, "mutation.args_invalid")
		if p := problemOf(t, rec); p.Detail != tt.detail {
			t.Errorf("%s: detail %q, want %q", tt.name, p.Detail, tt.detail)
		}
	}

	version := env.config(t, env.token).ConfigVersion
	decodeResult(t, env.send(t, "updateWorkspaceSettings", map[string]any{"fields": map[string]any{"timezone": "Europe/Prague", "default_locale": "cs", "week_starts_on": "sunday"}}))
	cfg := env.config(t, env.token)
	if s := cfg.Settings; s.DefaultLocale != "cs" || s.Timezone != "Europe/Prague" || s.WeekStartsOn != "sunday" || s.Version != 2 || cfg.ConfigVersion != version+1 {
		t.Fatalf("after update = %+v, config version %d", s, cfg.ConfigVersion)
	}
	ev := env.lastEvent(t, "settings.updated")
	if ev.Subject.Kind != "settings" || ev.Subject.ID != testWorkspaceID {
		t.Fatalf("event subject = %+v", ev.Subject)
	}
	// Every signed-in reader gets the event.
	env.colleague(t)
	reader := env.issue(t, reviewerID, "", "items:read")
	if got := env.feedTypes(t, reader, testWorkspaceID); len(got) != 1 || got[0] != "settings.updated" {
		t.Fatalf("reader feed = %v", got)
	}
	// The same values again change nothing.
	decodeResult(t, env.send(t, "updateWorkspaceSettings", map[string]any{"fields": map[string]any{"timezone": "Europe/Prague"}}))
	if s := env.config(t, env.token).Settings; s.Version != 2 {
		t.Fatalf("a no-op bumped the version to %d", s.Version)
	}

	// In a change set, the setting can be reverted.
	decodeResult(t, env.send(t, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "Plan in UTC",
		"steps": []any{map[string]any{"name": "updateWorkspaceSettings", "version": 1, "args": map[string]any{"fields": map[string]any{"timezone": "UTC"}}}}}))
	decodeResult(t, env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetA, "expected_config_version": env.config(t, env.token).ConfigVersion}))
	decodeResult(t, env.send(t, "revertChangeSet", map[string]any{"change_set_id": changeSetA, "revert_change_set_id": changeSetB, "title": "Back"}))
	decodeResult(t, env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetB, "expected_config_version": env.config(t, env.token).ConfigVersion}))
	if s := env.config(t, env.token).Settings; s.Timezone != "Europe/Prague" {
		t.Fatalf("after revert, timezone = %s", s.Timezone)
	}
}

func problemOf(t *testing.T, rec *httptest.ResponseRecorder) Problem {
	t.Helper()
	var p Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("problem: %v (%s)", err, rec.Body)
	}
	return p
}
