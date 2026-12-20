package api

import (
	"encoding/json"
	"testing"
)

func (e *itemsEnv) estimateOf(t *testing.T, itemID string) *int {
	t.Helper()
	var it struct {
		Item struct {
			Estimate *int `json:"estimate"`
		} `json:"item"`
	}
	if err := json.Unmarshal(e.get("/v1/items/"+itemID, "Bearer "+e.token).Body.Bytes(), &it); err != nil {
		t.Fatal(err)
	}
	return it.Item.Estimate
}

func TestEstimateScales(t *testing.T) {
	env := newItemsEnv(t)
	if s := env.workflow(t).Project.EstimateScale; s != "points" {
		t.Fatalf("new project scale = %q", s)
	}
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x", "estimate": 4}))

	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"estimate_scale": "fibonacci"}}))
	var payload struct {
		Changes map[string]struct{ From, To any } `json:"changes"`
	}
	_ = json.Unmarshal(env.lastEvent(t, "project.updated").Payload, &payload)
	if len(payload.Changes) != 1 || payload.Changes["estimate_scale"].From != "points" || payload.Changes["estimate_scale"].To != "fibonacci" {
		t.Fatalf("payload = %+v", payload)
	}
	// Existing estimates stay; new ones must fit the scale.
	if e := env.estimateOf(t, item1); e == nil || *e != 4 {
		t.Fatalf("kept estimate = %v", e)
	}
	tests := []struct {
		name     string
		mutation string
		args     map[string]any
	}{
		{"create an item", "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "y", "estimate": 4}},
		{"change an estimate", "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"estimate": 7}}},
		{"create a template", "createItemTemplate", map[string]any{"item_template_id": "0193a5e0-0000-7000-8000-00000000fe11", "project_id": newProject, "name": "Bug", "estimate": 4}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.send(t, tt.mutation, tt.args), 422, "item.estimate_not_in_scale")
		})
	}
	// Writing an estimate it already has, or clearing it, is fine.
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"estimate": 4, "title": "x2"}}))
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"estimate": 8}}))
	decodeResult(t, env.send(t, "createItemTemplate", map[string]any{"item_template_id": "0193a5e0-0000-7000-8000-00000000fe11", "project_id": newProject, "name": "Bug", "estimate": 13}))
	assertProblem(t, env.send(t, "updateItemTemplate", map[string]any{"item_template_id": "0193a5e0-0000-7000-8000-00000000fe11", "fields": map[string]any{"estimate": 12}}), 422, "item.estimate_not_in_scale")

	// T-shirt sizes are 1–6.
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"estimate_scale": "tshirt"}}))
	assertProblem(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"estimate": 0}}), 422, "item.estimate_not_in_scale")
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"estimate": 6}}))
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"estimate": nil}}))
	if e := env.estimateOf(t, item1); e != nil {
		t.Fatalf("cleared estimate = %v", *e)
	}

	assertProblem(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"estimate_scale": "days"}}), 400, "mutation.args_invalid")
	decodeResult(t, env.send(t, "createProject", map[string]any{"project_id": otherProj, "key": "APP", "name": "App", "estimate_scale": "hours"}))
	var d projectDetailJSON
	_ = json.Unmarshal(env.get("/v1/projects/"+otherProj, "Bearer "+env.token).Body.Bytes(), &d)
	if d.Project.EstimateScale != "hours" {
		t.Fatalf("created project = %+v", d.Project)
	}
}
