package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

func (e *itemsEnv) titles(t *testing.T, project string) []string {
	t.Helper()
	titles, _ := e.listItemTitles(t, "/v1/projects/"+project+"/items", e.token)
	return titles
}

func TestMoveItem_ReordersWithinAProject(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	for i, id := range []string{item1, item2, item3} {
		decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": id, "project_id": newProject, "title": []string{"one", "two", "three"}[i]}))
	}

	decodeResult(t, env.send(t, "moveItem", map[string]any{"item_id": item3, "after_item_id": nil}))
	if got := env.titles(t, newProject); !slices.Equal(got, []string{"three", "one", "two"}) {
		t.Fatalf("order = %v", got)
	}
	ev := env.lastEvent(t, "item.updated")
	var p itemUpdatedJSON
	_ = json.Unmarshal(ev.Payload, &p)
	if _, ok := p.Changes["rank"]; !ok || len(p.Changes) != 1 {
		t.Fatalf("payload = %s", ev.Payload)
	}
	decodeResult(t, env.send(t, "moveItem", map[string]any{"item_id": item1, "after_item_id": item2}))
	decodeResult(t, env.send(t, "moveItem", map[string]any{"item_id": item2, "after_item_id": item3}))
	if got := env.titles(t, newProject); !slices.Equal(got, []string{"three", "two", "one"}) {
		t.Fatalf("order = %v", got)
	}

	other := "0193a5e0-0000-7000-8000-00000000f1aa"
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": other, "project_id": otherProj, "title": "elsewhere"}))
	tests := []struct {
		name   string
		args   map[string]any
		status int
		reason string
	}{
		{"anchor in another project", map[string]any{"item_id": item1, "after_item_id": other}, 422, "item.anchor_not_found"},
		{"itself as anchor", map[string]any{"item_id": item1, "after_item_id": item1}, 422, "item.anchor_not_found"},
		{"neither project nor anchor", map[string]any{"item_id": item1}, 400, "mutation.args_invalid"},
		{"unknown project", map[string]any{"item_id": item1, "project_id": "0193a5e0-0000-7000-8000-00000000f0ff"}, 404, "project.not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.send(t, "moveItem", tt.args), tt.status, tt.reason)
		})
	}
}

func TestMoveItem_ToAnotherProject(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	var app projectDetailJSON
	_ = json.Unmarshal(env.get("/v1/projects/"+otherProj, "Bearer "+env.token).Body.Bytes(), &app)
	appTodo := ""
	for _, s := range app.Statuses {
		if s.Category == "todo" {
			appTodo = s.ID
		}
	}
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item3, "project_id": otherProj, "title": "already there"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "parent"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{
		"item_id": item2, "project_id": newProject, "title": "moving", "parent_item_id": item1,
		"status_id": env.statuses["todo"], "label_ids": []any{labelBug}, "cycle_id": cycle1,
	}))
	const child = "0193a5e0-0000-7000-8000-00000000f1ab"
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": child, "project_id": newProject, "title": "child", "parent_item_id": item2}))

	grace := env.colleague(t)
	decodeResult(t, env.sendAs(t, grace, "moveItem", map[string]any{"item_id": item2, "project_id": otherProj}))
	moved := env.item(t, item2).Item
	if moved.ProjectID != otherProj || moved.Number != 2 || moved.StatusID != appTodo || len(moved.LabelIDs) != 0 || moved.CycleID != nil || moved.ParentItemID != nil {
		t.Fatalf("moved = %+v", moved)
	}
	if got := env.titles(t, otherProj); !slices.Equal(got, []string{"already there", "moving"}) {
		t.Fatalf("order = %v, want the moved item last", got)
	}
	ev := env.lastEvent(t, "item.updated")
	var p struct {
		Changes map[string]json.RawMessage `json:"changes"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	for _, field := range []string{"project_id", "number", "rank", "status_id", "cycle_id", "parent_item_id", "label_ids"} {
		if _, ok := p.Changes[field]; !ok {
			t.Errorf("payload %s lacks %s", ev.Payload, field)
		}
	}
	if ev.Subject.ProjectID != otherProj {
		t.Fatalf("subject = %+v, want the target project", ev.Subject)
	}
	if c := env.item(t, child).Item; c.ParentItemID != nil || c.ProjectID != newProject {
		t.Fatalf("child = %+v", c)
	}

	// Moving it back based on the version before someone else's move
	// conflicts.
	res := decodeResult(t, env.send(t, "moveItem", map[string]any{"item_id": item2, "project_id": newProject}, 1))
	if res.Status != "conflict" {
		t.Fatalf("result = %+v", res)
	}

	ctx := context.Background()
	if err := env.db.InTx(ctx, func(tx *store.Tx) error {
		at := env.clock.Now()
		_, err := tx.SetProjectArchived(ctx, newProject, &at, at)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	assertProblem(t, env.send(t, "moveItem", map[string]any{"item_id": item2, "project_id": newProject}), 400, "project.archived")
}

func TestDeleteItem(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "parent"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "child", "parent_item_id": item1}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item3, "project_id": newProject, "title": "linked"}))
	ctx := context.Background()
	if err := env.db.InTx(ctx, func(tx *store.Tx) error {
		return tx.InsertItemLink(ctx, store.ItemLink{FromItemID: item3, ToItemID: item1, Kind: "relates"}, env.clock.Now())
	}); err != nil {
		t.Fatal(err)
	}

	// A delete based on a version from before someone else's change
	// conflicts.
	decodeResult(t, env.sendAs(t, env.colleague(t), "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"priority": 2}}))
	if res := decodeResult(t, env.send(t, "deleteItem", map[string]any{"item_id": item1}, 1)); res.Status != "conflict" {
		t.Fatalf("result = %+v", res)
	}

	res := decodeResult(t, env.send(t, "deleteItem", map[string]any{"item_id": item1}))
	if rec := env.get("/v1/items/"+item1, "Bearer "+env.token); rec.Code != http.StatusNotFound {
		t.Fatalf("deleted item = %d", rec.Code)
	}
	if c := env.item(t, item2).Item; c.ParentItemID != nil {
		t.Fatalf("child = %+v", c)
	}
	if links := env.item(t, item3).Links; len(links) != 0 {
		t.Fatalf("links = %+v", links)
	}
	ev := env.lastEvent(t, "item.deleted")
	if string(ev.Payload) != "{}" || ev.Subject.ID != item1 || ev.Seq != res.Seq {
		t.Fatalf("item.deleted = %+v", ev)
	}

	// Deleting again is applied without an event.
	again := decodeResult(t, env.send(t, "deleteItem", map[string]any{"item_id": item1}))
	if again.Status != "applied" || again.Seq != res.Seq {
		t.Fatalf("second delete = %+v", again)
	}
	assertProblem(t, env.send(t, "deleteItem", map[string]any{"item_id": "0193a5e0-0000-7000-8000-00000000f1ff"}), 404, "item.not_found")
}

func TestDeleteItem_HiddenItemIsNotFound(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "secret", "confidential": true}))
	noConfidential := env.issue(t, testHumanID, "", "items:write")
	env.n++
	rec := env.mutate(t, noConfidential, map[string]any{"client_mutation_id": mutationID(env.n), "name": "deleteItem", "version": 1, "args": map[string]any{"item_id": item1}})
	assertProblem(t, rec, 404, "item.not_found")
	if env.item(t, item1).Item.ID != item1 {
		t.Fatal("hidden item was deleted")
	}
}

func TestMoveItem_ReviewFallsBackToInProgress(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	var app projectDetailJSON
	_ = json.Unmarshal(env.get("/v1/projects/"+otherProj, "Bearer "+env.token).Body.Bytes(), &app)
	appInProgress := ""
	for _, s := range app.Statuses {
		if s.Category == "in_progress" && appInProgress == "" {
			appInProgress = s.ID
		}
	}
	decodeResult(t, env.send(t, "createStatus", map[string]any{"status_id": statusReview, "project_id": newProject, "name": "In review", "category": "review"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x", "status_id": statusReview}))
	decodeResult(t, env.send(t, "moveItem", map[string]any{"item_id": item1, "project_id": otherProj}))
	if got := env.item(t, item1).Item.StatusID; got != appInProgress {
		t.Fatalf("status = %s, want the target's in-progress status %s", got, appInProgress)
	}
}
