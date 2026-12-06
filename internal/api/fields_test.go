package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

const (
	fieldSeverity = "0193a5e0-0000-7000-8000-00000000fe01"
	fieldTier     = "0193a5e0-0000-7000-8000-00000000fe02"
	fieldOther    = "0193a5e0-0000-7000-8000-00000000fe03"
	optionLow     = "0193a5e0-0000-7000-8000-00000000f0a1"
	optionHigh    = "0193a5e0-0000-7000-8000-00000000f0a2"
)

func TestFields(t *testing.T) {
	env := newItemsEnv(t)
	options := []any{
		map[string]any{"id": optionLow, "name": "Low", "color": "gray"},
		map[string]any{"id": optionHigh, "name": "High", "color": "red"},
	}
	// A project's manager defines its fields.
	decodeResult(t, env.send(t, "createField", map[string]any{"field_id": fieldSeverity, "project_id": newProject, "key": "severity",
		"name": " Severity ", "type": "select", "options": options}))
	ev := env.lastEvent(t, "field.created")
	if ev.Subject.Kind != "field" || ev.Subject.ID != fieldSeverity || ev.Subject.ProjectID != newProject {
		t.Fatalf("field.created subject = %+v", ev.Subject)
	}
	// Workspace-wide fields are for owners and admins.
	tier := map[string]any{"field_id": fieldTier, "key": "tier", "name": "Customer tier", "type": "text"}
	assertProblem(t, env.send(t, "createField", tier), http.StatusForbidden, "permission.denied")
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}
	version := env.config(t, env.token).ConfigVersion
	decodeResult(t, env.send(t, "createField", tier))

	cfg := env.config(t, env.token)
	if cfg.ConfigVersion != version+1 || len(cfg.Fields) != 2 {
		t.Fatalf("config version %d (was %d), fields %+v", cfg.ConfigVersion, version, cfg.Fields)
	}
	ws, sev := cfg.Fields[0], cfg.Fields[1]
	if ws.ID != fieldTier || ws.ProjectID != nil || ws.Position != 0 || len(ws.Options) != 0 || ws.Version != 1 {
		t.Fatalf("workspace field = %+v", ws)
	}
	if sev.ID != fieldSeverity || sev.ProjectID == nil || *sev.ProjectID != newProject || sev.Name != "Severity" || len(sev.Options) != 2 || sev.Options[1].Name != "High" {
		t.Fatalf("project field = %+v", sev)
	}

	invalid := []struct {
		name   string
		args   map[string]any
		detail string
	}{
		{"a key with capitals", map[string]any{"key": "Bad"}, "/key"},
		{"a select without options", map[string]any{"type": "select"}, "/options"},
		{"a text field with options", map[string]any{"options": options}, "/options"},
		{"repeated option names", map[string]any{"type": "multi_select", "options": []any{options[0], map[string]any{"id": optionHigh, "name": "low", "color": "red"}}}, "/options/1"},
	}
	for _, tt := range invalid {
		args := map[string]any{"field_id": fieldOther, "key": "other", "name": "Other", "type": "text"}
		for k, v := range tt.args {
			args[k] = v
		}
		rec := env.send(t, "createField", args)
		assertProblem(t, rec, http.StatusBadRequest, "mutation.args_invalid")
		if p := problemOf(t, rec); p.Detail != tt.detail {
			t.Errorf("%s: detail %q, want %q", tt.name, p.Detail, tt.detail)
		}
	}
	// A key names one field among the workspace's and a project's.
	assertProblem(t, env.send(t, "createField", map[string]any{"field_id": fieldOther, "project_id": newProject, "key": "tier", "name": "Tier", "type": "text"}),
		http.StatusUnprocessableEntity, "field.key_taken")
	assertProblem(t, env.send(t, "createField", map[string]any{"field_id": fieldOther, "key": "severity", "name": "Severity", "type": "text"}),
		http.StatusUnprocessableEntity, "field.key_taken")

	// Options in use can't be removed; the others can be renamed and
	// reordered.
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "Crash"}))
	ctx := context.Background()
	if err := env.db.InTx(ctx, func(tx *store.Tx) error {
		return tx.SetCustomFieldValue(ctx, item1, "workspace", "severity", json.RawMessage(`"`+optionHigh+`"`), env.clock.Now())
	}); err != nil {
		t.Fatal(err)
	}
	assertProblem(t, env.send(t, "updateField", map[string]any{"field_id": fieldSeverity, "fields": map[string]any{"options": options[:1]}}),
		http.StatusUnprocessableEntity, "field.option_in_use")
	renamed := []any{map[string]any{"id": optionHigh, "name": "Critical", "color": "red"}, options[0]}
	decodeResult(t, env.send(t, "updateField", map[string]any{"field_id": fieldSeverity, "fields": map[string]any{"name": "Impact", "options": renamed, "position": 3}}))
	ev = env.lastEvent(t, "field.updated")
	var updated struct {
		Changes map[string]any
		Version int64
	}
	_ = json.Unmarshal(ev.Payload, &updated)
	if len(updated.Changes) != 3 || updated.Version != 2 {
		t.Fatalf("field.updated = %s", ev.Payload)
	}
	// The same values again change nothing.
	decodeResult(t, env.send(t, "updateField", map[string]any{"field_id": fieldSeverity, "fields": map[string]any{"name": "Impact"}}))
	if f := env.config(t, env.token).Fields[1]; f.Version != 2 || f.Name != "Impact" || f.Position != 3 || f.Options[0].Name != "Critical" {
		t.Fatalf("after update = %+v", f)
	}

	// Archiving keeps the field, and its key.
	decodeResult(t, env.send(t, "archiveField", map[string]any{"field_id": fieldTier}))
	env.lastEvent(t, "field.archived")
	decodeResult(t, env.send(t, "archiveField", map[string]any{"field_id": fieldTier}))
	if f := env.config(t, env.token).Fields[0]; f.ArchivedAt == nil || f.Version != 2 {
		t.Fatalf("archived field = %+v", f)
	}
	assertProblem(t, env.send(t, "createField", map[string]any{"field_id": fieldOther, "key": "tier", "name": "Tier", "type": "text"}),
		http.StatusUnprocessableEntity, "field.key_taken")
	decodeResult(t, env.send(t, "unarchiveField", map[string]any{"field_id": fieldTier}))
	env.lastEvent(t, "field.unarchived")
	assertProblem(t, env.send(t, "archiveField", map[string]any{"field_id": "0193a5e0-0000-7000-8000-00000000fe99"}), http.StatusNotFound, "field.not_found")

	// Every signed-in reader gets the events of workspace-wide fields.
	env.colleague(t)
	reader := env.issue(t, reviewerID, "", "items:read")
	if got := env.feedTypes(t, reader, fieldTier); len(got) != 3 {
		t.Fatalf("reader feed = %v", got)
	}

	// In a change set, a new field is archived again on revert.
	decodeResult(t, env.send(t, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "Track budgets",
		"steps": []any{map[string]any{"name": "createField", "version": 1, "args": map[string]any{"field_id": map[string]any{"$new": "budget"},
			"key": "budget", "name": "Budget", "type": "number"}}}}))
	decodeResult(t, env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetA, "expected_config_version": env.config(t, env.token).ConfigVersion}))
	decodeResult(t, env.send(t, "revertChangeSet", map[string]any{"change_set_id": changeSetA, "revert_change_set_id": changeSetB, "title": "No budgets"}))
	decodeResult(t, env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetB, "expected_config_version": env.config(t, env.token).ConfigVersion}))
	fields := env.config(t, env.token).Fields
	if len(fields) != 3 || fields[1].Key != "budget" || fields[1].ArchivedAt == nil {
		t.Fatalf("after revert, fields = %+v", fields)
	}
}
