package api

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

const (
	statusReview = "0193a5e0-0000-7000-8000-00000000f701"
	statusQA     = "0193a5e0-0000-7000-8000-00000000f702"
	labelNew     = "0193a5e0-0000-7000-8000-00000000f703"
	cycleNew     = "0193a5e0-0000-7000-8000-00000000f704"
)

func (e *itemsEnv) workflow(t *testing.T) projectDetailJSON {
	t.Helper()
	var d projectDetailJSON
	_ = json.Unmarshal(e.get("/v1/projects/"+newProject, "Bearer "+e.token).Body.Bytes(), &d)
	return d
}

func statusOrder(d projectDetailJSON) []string {
	var ids []string
	for _, s := range d.Statuses {
		ids = append(ids, s.ID)
	}
	return ids
}

func TestStatuses_CreateReorderRenameAndDelete(t *testing.T) {
	env := newItemsEnv(t)
	before := statusOrder(env.workflow(t))

	// Default: last. Then one after the first status.
	decodeResult(t, env.send(t, "createStatus", map[string]any{"status_id": statusReview, "project_id": newProject, "name": "Review", "category": "in_progress"}))
	decodeResult(t, env.send(t, "createStatus", map[string]any{"status_id": statusQA, "project_id": newProject, "name": "QA", "category": "in_progress", "after_status_id": before[0]}))
	got := statusOrder(env.workflow(t))
	want := slices.Concat([]string{before[0], statusQA}, before[1:], []string{statusReview})
	if !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	env.lastEvent(t, "status.created")
	env.lastEvent(t, "status.updated") // the statuses that moved down

	// Move QA first and rename a default status.
	decodeResult(t, env.send(t, "updateStatus", map[string]any{"status_id": statusQA, "fields": map[string]any{"after_status_id": nil}}))
	if got := statusOrder(env.workflow(t)); got[0] != statusQA {
		t.Fatalf("order = %v", got)
	}
	decodeResult(t, env.send(t, "updateStatus", map[string]any{"status_id": env.statuses["todo"], "fields": map[string]any{"name": "Ready"}}))
	ev := env.lastEvent(t, "status.updated")
	var p struct {
		Changes map[string]struct{ From, To any } `json:"changes"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	if p.Changes["name"].To != "Ready" || p.Changes["name_key"].From != "status.todo" || p.Changes["name_key"].To != nil {
		t.Fatalf("payload = %s", ev.Payload)
	}

	tests := []struct {
		name   string
		mut    string
		args   map[string]any
		status int
		reason string
	}{
		{"name taken", "createStatus", map[string]any{"status_id": "0193a5e0-0000-7000-8000-00000000f7f1", "project_id": newProject, "name": "qa", "category": "todo"}, 422, "status.name_taken"},
		{"unknown anchor", "createStatus", map[string]any{"status_id": "0193a5e0-0000-7000-8000-00000000f7f2", "project_id": newProject, "name": "X", "category": "todo", "after_status_id": "0193a5e0-0000-7000-8000-00000000f7ff"}, 422, "status.anchor_not_found"},
		{"last of its category", "updateStatus", map[string]any{"status_id": env.statuses["done"], "fields": map[string]any{"category": "todo"}}, 422, "status.last_in_category"},
		{"delete the last of its category", "deleteStatus", map[string]any{"status_id": env.statuses["done"]}, 422, "status.last_in_category"},
		{"replacement is itself", "deleteStatus", map[string]any{"status_id": statusQA, "replacement_status_id": statusQA}, 422, "status.not_in_project"},
		{"unknown status", "updateStatus", map[string]any{"status_id": "0193a5e0-0000-7000-8000-00000000f7ff", "fields": map[string]any{"name": "x"}}, 404, "status.not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.send(t, tt.mut, tt.args), tt.status, tt.reason)
		})
	}

	// Deleting moves its items to the first other status of the category.
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x", "status_id": statusQA}))
	decodeResult(t, env.send(t, "deleteStatus", map[string]any{"status_id": statusQA}))
	moved := env.item(t, item1).Item.StatusID
	if moved == statusQA || moved == "" {
		t.Fatalf("item status = %s", moved)
	}
	if ev := env.lastEvent(t, "item.updated"); ev.Seq >= env.lastEvent(t, "status.deleted").Seq {
		t.Fatal("item.updated must come before status.deleted")
	}
	if got := statusOrder(env.workflow(t)); slices.Contains(got, statusQA) {
		t.Fatalf("deleted status still listed: %v", got)
	}
}

func TestLabels_CreateUpdateDelete(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createLabel", map[string]any{"label_id": labelNew, "project_id": newProject, "name": "Bug", "color": "red"}))
	env.lastEvent(t, "label.created")
	assertProblem(t, env.send(t, "createLabel", map[string]any{"label_id": "0193a5e0-0000-7000-8000-00000000f7f3", "project_id": newProject, "name": "bug", "color": "blue"}), 422, "label.name_taken")

	decodeResult(t, env.send(t, "updateLabel", map[string]any{"label_id": labelNew, "fields": map[string]any{"name": "Defect", "color": "orange"}}))
	env.lastEvent(t, "label.updated")
	if l := env.workflow(t).Labels; len(l) != 1 || l[0].Name != "Defect" || l[0].Color != "orange" {
		t.Fatalf("labels = %+v", l)
	}

	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x", "label_ids": []any{labelNew}}))
	version := env.item(t, item1).Item.Version
	res := decodeResult(t, env.send(t, "deleteLabel", map[string]any{"label_id": labelNew}))
	if it := env.item(t, item1).Item; len(it.LabelIDs) != 0 || it.Version != version {
		t.Fatalf("item after label delete = %+v", it)
	}
	env.lastEvent(t, "label.deleted")
	if again := decodeResult(t, env.send(t, "deleteLabel", map[string]any{"label_id": labelNew})); again.Seq != res.Seq {
		t.Fatalf("second delete = %+v", again)
	}
	assertProblem(t, env.send(t, "updateLabel", map[string]any{"label_id": labelNew, "fields": map[string]any{"name": "x"}}), 404, "label.not_found")
}

func TestLabels_Description(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createLabel", map[string]any{"label_id": labelNew, "project_id": newProject, "name": "Bug", "color": "red",
		"description": "  Something is broken for users. "}))
	if l := env.workflow(t).Labels; len(l) != 1 || l[0].Description != "Something is broken for users." {
		t.Fatalf("labels = %+v", l)
	}
	decodeResult(t, env.send(t, "updateLabel", map[string]any{"label_id": labelNew, "fields": map[string]any{"description": "Broken behaviour."}}))
	ev := env.lastEvent(t, "label.updated")
	var p struct {
		Changes map[string]struct{ From, To string } `json:"changes"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	if len(p.Changes) != 1 || p.Changes["description"].From != "Something is broken for users." || p.Changes["description"].To != "Broken behaviour." {
		t.Fatalf("payload = %s", ev.Payload)
	}
	// Renaming keeps the description; empty clears it.
	decodeResult(t, env.send(t, "updateLabel", map[string]any{"label_id": labelNew, "fields": map[string]any{"name": "Defect"}}))
	if l := env.workflow(t).Labels; l[0].Description != "Broken behaviour." {
		t.Fatalf("labels = %+v", l)
	}
	decodeResult(t, env.send(t, "updateLabel", map[string]any{"label_id": labelNew, "fields": map[string]any{"description": ""}}))
	if l := env.workflow(t).Labels; l[0].Description != "" || l[0].Version != 4 {
		t.Fatalf("labels = %+v", l)
	}
	long := strings.Repeat("a", 501)
	assertProblem(t, env.send(t, "updateLabel", map[string]any{"label_id": labelNew, "fields": map[string]any{"description": long}}), 400, "mutation.args_invalid")
	assertProblem(t, env.send(t, "createLabel", map[string]any{"label_id": "0193a5e0-0000-7000-8000-00000000f7f3", "project_id": newProject, "name": "Docs", "color": "blue", "description": long}), 400, "mutation.args_invalid")
}

func TestCycles_Goal(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createCycle", map[string]any{"cycle_id": cycleNew, "project_id": newProject, "name": "Week 1", "starts_on": "2027-01-04", "ends_on": "2027-01-10",
		"goal": "  Ship sign-in with passkeys. "}))
	if c := env.workflow(t).Cycles; len(c) != 1 || c[0].Goal != "Ship sign-in with passkeys." {
		t.Fatalf("cycles = %+v", c)
	}
	decodeResult(t, env.send(t, "updateCycle", map[string]any{"cycle_id": cycleNew, "fields": map[string]any{"goal": "Ship passkeys."}}))
	ev := env.lastEvent(t, "cycle.updated")
	var p struct {
		Changes map[string]struct{ From, To string } `json:"changes"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	if len(p.Changes) != 1 || p.Changes["goal"].From != "Ship sign-in with passkeys." || p.Changes["goal"].To != "Ship passkeys." {
		t.Fatalf("payload = %s", ev.Payload)
	}
	// Renaming keeps the goal; empty clears it.
	decodeResult(t, env.send(t, "updateCycle", map[string]any{"cycle_id": cycleNew, "fields": map[string]any{"name": "Sprint 1"}}))
	if c := env.workflow(t).Cycles; c[0].Goal != "Ship passkeys." {
		t.Fatalf("cycles = %+v", c)
	}
	decodeResult(t, env.send(t, "updateCycle", map[string]any{"cycle_id": cycleNew, "fields": map[string]any{"goal": ""}}))
	if c := env.workflow(t).Cycles; c[0].Goal != "" || c[0].Version != 4 {
		t.Fatalf("cycles = %+v", c)
	}
	long := strings.Repeat("a", 501)
	assertProblem(t, env.send(t, "updateCycle", map[string]any{"cycle_id": cycleNew, "fields": map[string]any{"goal": long}}), 400, "mutation.args_invalid")
	assertProblem(t, env.send(t, "createCycle", map[string]any{"cycle_id": "0193a5e0-0000-7000-8000-00000000f7f4", "project_id": newProject, "name": "Week 2", "starts_on": "2027-01-11", "ends_on": "2027-01-17", "goal": long}), 400, "mutation.args_invalid")
}

func TestCycles_CreateUpdateDelete(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createCycle", map[string]any{"cycle_id": cycleNew, "project_id": newProject, "name": "Week 1", "starts_on": "2027-01-04", "ends_on": "2027-01-10"}))
	env.lastEvent(t, "cycle.created")
	assertProblem(t, env.send(t, "createCycle", map[string]any{"cycle_id": "0193a5e0-0000-7000-8000-00000000f7f4", "project_id": newProject, "name": "Bad", "starts_on": "2027-01-10", "ends_on": "2027-01-04"}), 422, "cycle.dates_invalid")
	assertProblem(t, env.send(t, "updateCycle", map[string]any{"cycle_id": cycleNew, "fields": map[string]any{"ends_on": "2027-01-01"}}), 422, "cycle.dates_invalid")

	decodeResult(t, env.send(t, "updateCycle", map[string]any{"cycle_id": cycleNew, "fields": map[string]any{"name": "Sprint 1", "ends_on": "2027-01-17"}}))
	ev := env.lastEvent(t, "cycle.updated")
	var p struct {
		Changes map[string]struct{ From, To string } `json:"changes"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	if p.Changes["ends_on"].To != "2027-01-17" || p.Changes["name"].To != "Sprint 1" {
		t.Fatalf("payload = %s", ev.Payload)
	}

	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x", "cycle_id": cycleNew}))
	decodeResult(t, env.send(t, "deleteCycle", map[string]any{"cycle_id": cycleNew}))
	if it := env.item(t, item1).Item; it.CycleID != nil || it.Version != 1 {
		t.Fatalf("item after cycle delete = %+v", it)
	}
	env.lastEvent(t, "cycle.deleted")
}

func TestStatuses_ReviewCategoryIsOptional(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createStatus", map[string]any{"status_id": statusReview, "project_id": newProject, "name": "In review", "category": "review", "after_status_id": env.statuses["in_progress"]}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x", "status_id": statusReview}))

	// The only review status can change category and back: review is optional.
	decodeResult(t, env.send(t, "updateStatus", map[string]any{"status_id": statusReview, "fields": map[string]any{"category": "in_progress"}}))
	decodeResult(t, env.send(t, "updateStatus", map[string]any{"status_id": statusReview, "fields": map[string]any{"category": "review"}}))

	// Deleting the only review status moves its items to the first in-progress status.
	decodeResult(t, env.send(t, "deleteStatus", map[string]any{"status_id": statusReview}))
	if got := env.item(t, item1).Item.StatusID; got != env.statuses["in_progress"] {
		t.Fatalf("item status = %s, want the in-progress status %s", got, env.statuses["in_progress"])
	}
}

func TestStatuses_Limits(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createStatus", map[string]any{"status_id": statusReview, "project_id": newProject, "name": "In review", "category": "review", "wip_limit": 3}))
	limitOf := func(id string) *int {
		for _, s := range env.workflow(t).Statuses {
			if s.ID == id {
				return s.WIPLimit
			}
		}
		t.Fatalf("status %s not listed", id)
		return nil
	}
	if l := limitOf(statusReview); l == nil || *l != 3 {
		t.Fatalf("limit = %v", l)
	}

	decodeResult(t, env.send(t, "updateStatus", map[string]any{"status_id": statusReview, "fields": map[string]any{"wip_limit": 5}}))
	var p struct {
		Changes map[string]struct{ From, To any } `json:"changes"`
	}
	_ = json.Unmarshal(env.lastEvent(t, "status.updated").Payload, &p)
	if len(p.Changes) != 1 || p.Changes["wip_limit"].From != 3.0 || p.Changes["wip_limit"].To != 5.0 {
		t.Fatalf("payload = %+v", p)
	}
	decodeResult(t, env.send(t, "updateStatus", map[string]any{"status_id": statusReview, "fields": map[string]any{"wip_limit": nil}}))
	if l := limitOf(statusReview); l != nil {
		t.Fatalf("limit after clearing = %v", *l)
	}
	assertProblem(t, env.send(t, "updateStatus", map[string]any{"status_id": statusReview, "fields": map[string]any{"wip_limit": 0}}), 400, "mutation.args_invalid")
	assertProblem(t, env.send(t, "createStatus", map[string]any{"status_id": statusQA, "project_id": newProject, "name": "QA", "category": "todo", "wip_limit": 1000}), 400, "mutation.args_invalid")
}
