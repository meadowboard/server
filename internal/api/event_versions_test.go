package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

// findVersion returns the version of the object with id anywhere in v.
func findVersion(v any, id string) (float64, bool) {
	switch x := v.(type) {
	case map[string]any:
		if x["id"] == id {
			if ver, ok := x["version"].(float64); ok {
				return ver, true
			}
		}
		for _, c := range x {
			if ver, ok := findVersion(c, id); ok {
				return ver, true
			}
		}
	case []any:
		for _, c := range x {
			if ver, ok := findVersion(c, id); ok {
				return ver, true
			}
		}
	}
	return 0, false
}

// Every event that changes a synced project, status, label or cycle
// carries the version it leaves, so a client following the stream holds
// the same version as a new snapshot (specs/events.md).
func TestEvents_UpdatesCarryTheSubjectsVersion(t *testing.T) {
	env := newItemsEnv(t)
	const labelNew, cycleNew = "0193a5e0-0000-7000-8000-00000000f7f1", "0193a5e0-0000-7000-8000-00000000f7f2"
	decodeResult(t, env.send(t, "createLabel", map[string]any{"label_id": labelNew, "project_id": newProject, "name": "Bug", "color": "red"}))
	decodeResult(t, env.send(t, "createCycle", map[string]any{"cycle_id": cycleNew, "project_id": newProject, "name": "Week 1", "starts_on": "2027-01-04", "ends_on": "2027-01-10"}))

	for _, tc := range []struct {
		name, event, id string
		args            map[string]any
	}{
		{"updateProject", "project.updated", newProject, map[string]any{"project_id": newProject, "fields": map[string]any{"name": "Renamed"}}},
		{"updateStatus", "status.updated", env.statuses["todo"], map[string]any{"status_id": env.statuses["todo"], "fields": map[string]any{"name": "Ready"}}},
		{"updateLabel", "label.updated", labelNew, map[string]any{"label_id": labelNew, "fields": map[string]any{"name": "Defect"}}},
		{"updateCycle", "cycle.updated", cycleNew, map[string]any{"cycle_id": cycleNew, "fields": map[string]any{"name": "Sprint 1"}}},
		{"archiveProject", "project.archived", newProject, map[string]any{"project_id": newProject}},
		{"unarchiveProject", "project.unarchived", newProject, map[string]any{"project_id": newProject}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if r := decodeResult(t, env.send(t, tc.name, tc.args)); r.Status != "applied" {
				t.Fatalf("result = %+v", r)
			}
			var p struct {
				Version *float64 `json:"version"`
			}
			ev := env.lastEvent(t, tc.event)
			_ = json.Unmarshal(ev.Payload, &p)
			var snap any
			if code := env.getJSON(t, "/v1/sync/snapshot?scope="+newProject, env.token, &snap); code != http.StatusOK {
				t.Fatalf("snapshot = %d", code)
			}
			want, ok := findVersion(snap, tc.id)
			if !ok || p.Version == nil || *p.Version != want {
				t.Fatalf("payload %s, snapshot version %v", ev.Payload, want)
			}
		})
	}
}
