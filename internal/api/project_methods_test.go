package api

import (
	"encoding/json"
	"slices"
	"testing"
)

func categories(d projectDetailJSON) []string {
	var out []string
	for _, s := range d.Statuses {
		out = append(out, s.Category)
	}
	return out
}

func TestProjectMethods(t *testing.T) {
	env := newItemsEnv(t)

	// Without a method, a project is relay: no features, and a review status.
	const relay = "0193a5e0-0000-7000-8000-00000000fa00"
	decodeResult(t, env.send(t, "createProject", map[string]any{"project_id": relay, "key": "DEF", "name": "Default"}))
	var d projectDetailJSON
	_ = json.Unmarshal(env.get("/v1/projects/"+relay, "Bearer "+env.token).Body.Bytes(), &d)
	if d.Project.Method != "relay" || len(d.Project.Features) != 0 {
		t.Fatalf("default project = %+v", d.Project)
	}
	if got, want := categories(d), []string{"backlog", "todo", "in_progress", "review", "done", "cancelled"}; !slices.Equal(got, want) {
		t.Fatalf("statuses = %v, want %v", got, want)
	}
	if k := d.Statuses[3].NameKey; k == nil || *k != "status.review" {
		t.Fatalf("review status = %+v", d.Statuses[3])
	}

	tests := []struct {
		name       string
		method     string
		features   []string
		categories []string
	}{
		{"scrum", "scrum", []string{"cycles", "estimates"}, []string{"backlog", "todo", "in_progress", "done", "cancelled"}},
		{"kanban", "kanban", []string{}, []string{"backlog", "todo", "in_progress", "done", "cancelled"}},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := []string{"0193a5e0-0000-7000-8000-00000000fa01", "0193a5e0-0000-7000-8000-00000000fa02"}[i]
			decodeResult(t, env.send(t, "createProject", map[string]any{"project_id": id, "key": []string{"SCR", "KAN"}[i], "name": tt.name, "method": tt.method}))
			var d projectDetailJSON
			_ = json.Unmarshal(env.get("/v1/projects/"+id, "Bearer "+env.token).Body.Bytes(), &d)
			if d.Project.Method != tt.method || !slices.Equal(d.Project.Features, tt.features) {
				t.Fatalf("project = %+v", d.Project)
			}
			if got := categories(d); !slices.Equal(got, tt.categories) {
				t.Fatalf("statuses = %v, want %v", got, tt.categories)
			}
		})
	}

	// Features given explicitly win over the method's.
	decodeResult(t, env.send(t, "createProject", map[string]any{"project_id": "0193a5e0-0000-7000-8000-00000000fa03", "key": "REL", "name": "r", "method": "relay", "features": []string{"releases"}}))
	var r projectDetailJSON
	_ = json.Unmarshal(env.get("/v1/projects/0193a5e0-0000-7000-8000-00000000fa03", "Bearer "+env.token).Body.Bytes(), &r)
	if !slices.Equal(r.Project.Features, []string{"releases"}) {
		t.Fatalf("features = %v", r.Project.Features)
	}

	// Switching the method changes nothing else.
	before := env.workflow(t)
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"method": "relay"}}))
	var payload struct {
		Changes map[string]struct{ From, To any } `json:"changes"`
	}
	_ = json.Unmarshal(env.lastEvent(t, "project.updated").Payload, &payload)
	if len(payload.Changes) != 1 || payload.Changes["method"].From != "kanban" || payload.Changes["method"].To != "relay" {
		t.Fatalf("payload = %+v", payload)
	}
	after := env.workflow(t)
	if after.Project.Method != "relay" || !slices.Equal(statusOrder(after), statusOrder(before)) || !slices.Equal(after.Project.Features, before.Project.Features) {
		t.Fatalf("after switching = %+v", after)
	}

	assertProblem(t, env.send(t, "createProject", map[string]any{"project_id": "0193a5e0-0000-7000-8000-00000000fa04", "key": "BAD", "name": "x", "method": "waterfall"}), 400, "mutation.args_invalid")
	assertProblem(t, env.send(t, "createProject", map[string]any{"project_id": "0193a5e0-0000-7000-8000-00000000fa05", "key": "BAD", "name": "x", "method": "scrum",
		"status_ids": map[string]any{"review": "0193a5e0-0000-7000-8000-00000000fa06"}}), 400, "mutation.args_invalid")
	assertProblem(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"method": "waterfall"}}), 400, "mutation.args_invalid")
}
