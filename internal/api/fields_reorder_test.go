package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
)

// fieldOrder returns the ids of the workspace-wide fields, or of a
// project's fields, in order.
func (e *itemsEnv) fieldOrder(t *testing.T, projectID *string) []string {
	t.Helper()
	var ids []string
	for _, f := range e.config(t, e.token).Fields {
		if (f.ProjectID == nil && projectID == nil) || (f.ProjectID != nil && projectID != nil && *f.ProjectID == *projectID) {
			ids = append(ids, f.ID)
		}
	}
	return ids
}

// fieldMoves returns the position changes of the field.updated events
// after seq.
func (e *itemsEnv) fieldMoves(t *testing.T, after int64) map[string][2]int {
	t.Helper()
	events, err := e.db.EventsAfter(context.Background(), after, 1000)
	if err != nil {
		t.Fatal(err)
	}
	catalog, _ := spec.Mutations()
	moves := map[string][2]int{}
	for _, ev := range events {
		if ev.Type != "field.updated" {
			continue
		}
		if err := catalog.ValidateEventPayload(ev.Type, ev.Payload); err != nil {
			t.Fatalf("field.updated payload %s does not match the spec: %v", ev.Payload, err)
		}
		var p struct {
			Changes map[string]struct{ From, To int }
		}
		if err := json.Unmarshal(ev.Payload, &p); err != nil || len(p.Changes) != 1 {
			t.Fatalf("field.updated = %s", ev.Payload)
		}
		moves[ev.Subject.ID] = [2]int{p.Changes["position"].From, p.Changes["position"].To}
	}
	return moves
}

func (e *itemsEnv) headSeq(t *testing.T) int64 {
	t.Helper()
	events, err := e.db.EventsAfter(context.Background(), 0, 100000)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 {
		return 0
	}
	return events[len(events)-1].Seq
}

func TestReorderFields(t *testing.T) {
	env := newItemsEnv(t)
	const fieldD = "0193a5e0-0000-7000-8000-00000000fe04"
	project := newProject
	// Workspace-wide fields are reordered by owners and admins.
	assertProblem(t, env.send(t, "reorderFields", map[string]any{"field_ids": []string{fieldTier}}), http.StatusForbidden, "permission.denied")
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}
	for _, f := range []struct{ id, key string }{{fieldTier, "tier"}, {fieldOther, "other"}, {fieldD, "region"}} {
		decodeResult(t, env.send(t, "createField", map[string]any{"field_id": f.id, "key": f.key, "name": f.key, "type": "text"}))
	}
	decodeResult(t, env.send(t, "createField", map[string]any{"field_id": fieldSeverity, "project_id": project, "key": "severity", "name": "Severity", "type": "text"}))
	if got := env.fieldOrder(t, nil); !slices.Equal(got, []string{fieldTier, fieldOther, fieldD}) {
		t.Fatalf("initial order = %v", got)
	}

	// Listing one field moves it to the top; the rest keep their order.
	version, seq := env.config(t, env.token).ConfigVersion, env.headSeq(t)
	decodeResult(t, env.send(t, "reorderFields", map[string]any{"field_ids": []string{fieldD}}))
	if got := env.fieldOrder(t, nil); !slices.Equal(got, []string{fieldD, fieldTier, fieldOther}) {
		t.Fatalf("order = %v", got)
	}
	want := map[string][2]int{fieldD: {2, 0}, fieldTier: {0, 1}, fieldOther: {1, 2}}
	if got := env.fieldMoves(t, seq); len(got) != 3 || got[fieldD] != want[fieldD] || got[fieldTier] != want[fieldTier] || got[fieldOther] != want[fieldOther] {
		t.Fatalf("moves = %v", got)
	}
	if v := env.config(t, env.token).ConfigVersion; v != version+1 {
		t.Fatalf("config version %d, want %d", v, version+1)
	}

	// A reorder that moves nothing has no event and keeps the version.
	version, seq = env.config(t, env.token).ConfigVersion, env.headSeq(t)
	decodeResult(t, env.send(t, "reorderFields", map[string]any{"field_ids": []string{fieldD, fieldTier}}))
	if got := env.fieldMoves(t, seq); len(got) != 0 || env.config(t, env.token).ConfigVersion != version {
		t.Fatalf("no-op reorder moved %v", got)
	}

	// Archived fields can be listed; only moved fields get events.
	decodeResult(t, env.send(t, "archiveField", map[string]any{"field_id": fieldOther}))
	seq = env.headSeq(t)
	decodeResult(t, env.send(t, "reorderFields", map[string]any{"field_ids": []string{fieldD, fieldOther, fieldTier}}))
	if got := env.fieldOrder(t, nil); !slices.Equal(got, []string{fieldD, fieldOther, fieldTier}) {
		t.Fatalf("order = %v", got)
	}
	if got := env.fieldMoves(t, seq); len(got) != 2 || got[fieldOther] != [2]int{2, 1} || got[fieldTier] != [2]int{1, 2} {
		t.Fatalf("moves = %v", got)
	}

	invalid := []struct {
		name   string
		args   map[string]any
		status int
		reason string
		detail string
	}{
		{"no fields", map[string]any{"field_ids": []string{}}, http.StatusBadRequest, "mutation.args_invalid", ""},
		{"a repeated field", map[string]any{"field_ids": []string{fieldD, fieldTier, fieldD}}, http.StatusBadRequest, "mutation.args_invalid", ""},
		{"another scope's field", map[string]any{"field_ids": []string{fieldD, fieldSeverity}}, http.StatusNotFound, "field.not_found", "/field_ids/1"},
		{"an unknown field", map[string]any{"field_ids": []string{"0193a5e0-0000-7000-8000-00000000fe99"}}, http.StatusNotFound, "field.not_found", "/field_ids/0"},
		{"an unknown project", map[string]any{"project_id": "0193a5e0-0000-7000-8000-0000000000ff", "field_ids": []string{fieldSeverity}}, http.StatusNotFound, "project.not_found", ""},
	}
	for _, tt := range invalid {
		rec := env.send(t, "reorderFields", tt.args)
		assertProblem(t, rec, tt.status, tt.reason)
		if p := problemOf(t, rec); tt.detail != "" && p.Detail != tt.detail {
			t.Errorf("%s: detail %q, want %q", tt.name, p.Detail, tt.detail)
		}
	}

	// A project's fields are reordered on their own.
	const fieldE = "0193a5e0-0000-7000-8000-00000000fe05"
	decodeResult(t, env.send(t, "createField", map[string]any{"field_id": fieldE, "project_id": project, "key": "effort", "name": "Effort", "type": "number"}))
	decodeResult(t, env.send(t, "reorderFields", map[string]any{"project_id": project, "field_ids": []string{fieldE}}))
	if got := env.fieldOrder(t, &project); !slices.Equal(got, []string{fieldE, fieldSeverity}) {
		t.Fatalf("project order = %v", got)
	}
	if got := env.fieldOrder(t, nil); !slices.Equal(got, []string{fieldD, fieldOther, fieldTier}) {
		t.Fatalf("workspace order changed to %v", got)
	}

	// In a change set, revert restores the whole previous order.
	decodeResult(t, env.send(t, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "Tier first",
		"steps": []any{map[string]any{"name": "reorderFields", "version": 1, "args": map[string]any{"field_ids": []string{fieldTier}}}}}))
	decodeResult(t, env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetA, "expected_config_version": env.config(t, env.token).ConfigVersion}))
	if got := env.fieldOrder(t, nil); !slices.Equal(got, []string{fieldTier, fieldD, fieldOther}) {
		t.Fatalf("applied order = %v", got)
	}
	decodeResult(t, env.send(t, "revertChangeSet", map[string]any{"change_set_id": changeSetA, "revert_change_set_id": changeSetB, "title": "Undo"}))
	decodeResult(t, env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetB, "expected_config_version": env.config(t, env.token).ConfigVersion}))
	if got := env.fieldOrder(t, nil); !slices.Equal(got, []string{fieldD, fieldOther, fieldTier}) {
		t.Fatalf("reverted order = %v", got)
	}
}
