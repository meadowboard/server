package api

import (
	"encoding/json"
	"testing"
)

func TestItemSchedule_CreateAndUpdate(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{
		"item_id": item1, "project_id": newProject, "title": "Planned",
		"start_on": "2027-03-01", "due_on": "2027-03-12", "estimate": 5,
	}))
	it := env.item(t, item1).Item
	if it.StartOn == nil || *it.StartOn != "2027-03-01" || it.DueOn == nil || *it.DueOn != "2027-03-12" || it.Estimate == nil || *it.Estimate != 5 {
		t.Fatalf("item = %+v", it)
	}

	// Moving the due day later and clearing the estimate.
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"due_on": "2027-03-19", "estimate": nil}}))
	it = env.item(t, item1).Item
	if *it.DueOn != "2027-03-19" || it.Estimate != nil || it.Version != 2 {
		t.Fatalf("item = %+v", it)
	}
	var p struct {
		Changes map[string]struct {
			From any `json:"from"`
			To   any `json:"to"`
		} `json:"changes"`
	}
	_ = json.Unmarshal(env.lastEvent(t, "item.updated").Payload, &p)
	if c := p.Changes["due_on"]; c.From != "2027-03-12" || c.To != "2027-03-19" {
		t.Fatalf("due_on change = %+v", c)
	}
	if c, ok := p.Changes["estimate"]; !ok || c.From != float64(5) || c.To != nil {
		t.Fatalf("estimate change = %+v", c)
	}
	if len(p.Changes) != 2 {
		t.Fatalf("changes = %+v, want due_on and estimate only", p.Changes)
	}

	// The same day again changes nothing.
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"start_on": "2027-03-01"}}))
	if it := env.item(t, item1).Item; it.Version != 2 {
		t.Fatalf("no-op changed the item: %+v", it)
	}
	// Clearing the start day leaves the due day alone.
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"start_on": nil}}))
	if it := env.item(t, item1).Item; it.StartOn != nil || it.DueOn == nil {
		t.Fatalf("item = %+v", it)
	}
}

func TestItemSchedule_Rejections(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x", "start_on": "2027-03-10"}))

	assertProblem(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "y", "start_on": "2027-03-10", "due_on": "2027-03-09"}), 422, "item.due_before_start")
	tests := []struct {
		name   string
		fields map[string]any
		status int
		reason string
	}{
		{"due before the current start", map[string]any{"due_on": "2027-03-09"}, 422, "item.due_before_start"},
		{"start after the new due", map[string]any{"start_on": "2027-03-20", "due_on": "2027-03-15"}, 422, "item.due_before_start"},
		{"not a date", map[string]any{"due_on": "2027-13-01"}, 400, "mutation.args_invalid"},
		{"a time, not a day", map[string]any{"due_on": "2027-03-12T10:00:00Z"}, 400, "mutation.args_invalid"},
		{"negative estimate", map[string]any{"estimate": -1}, 400, "mutation.args_invalid"},
		{"estimate too large", map[string]any{"estimate": 1001}, 400, "mutation.args_invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": tt.fields}), tt.status, tt.reason)
		})
	}
}
