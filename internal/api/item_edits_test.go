package api

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/store"
)

const (
	item3      = "0193a5e0-0000-7000-8000-00000000f103"
	labelBug   = "0193a5e0-0000-7000-8000-00000000f301"
	labelOther = "0193a5e0-0000-7000-8000-00000000f302"
	cycle1     = "0193a5e0-0000-7000-8000-00000000f401"
	otherProj  = "0193a5e0-0000-7000-8000-00000000f002"
)

// withWorkflow adds a label and a cycle to WEB, and a project APP with a
// label of its own.
func (e *itemsEnv) withWorkflow(t *testing.T) {
	t.Helper()
	decodeResult(t, e.mutate(t, e.token, createProjectBody(2, otherProj, "APP")))
	ctx := context.Background()
	err := e.db.InTx(ctx, func(tx *store.Tx) error {
		if err := tx.InsertLabel(ctx, store.Label{ID: labelBug, ProjectID: newProject, Name: "bug", ColorToken: "red"}, e.clock.Now()); err != nil {
			return err
		}
		if err := tx.InsertLabel(ctx, store.Label{ID: labelOther, ProjectID: otherProj, Name: "bug", ColorToken: "red"}, e.clock.Now()); err != nil {
			return err
		}
		start := time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC)
		return tx.InsertCycle(ctx, store.Cycle{ID: cycle1, ProjectID: newProject, Name: "Week 1", StartsOn: start, EndsOn: start.AddDate(0, 0, 6)}, e.clock.Now())
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUpdateItemFields_ChangesOnlyWhatDiffers(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "Parent"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "Child", "body_md": "old"}))

	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item2, "fields": map[string]any{
		"title": " Child ", "body_md": "new <script>x</script>", "priority": 1, "cycle_id": cycle1, "parent_item_id": item1,
	}}))
	it := env.item(t, item2).Item
	if it.Title != "Child" || it.BodyMD != "new x" || it.Priority != 1 || it.CycleID == nil || *it.CycleID != cycle1 || it.ParentItemID == nil || *it.ParentItemID != item1 || it.Version != 2 {
		t.Fatalf("item = %+v", it)
	}
	ev := env.lastEvent(t, "item.updated")
	var p itemUpdatedJSON
	_ = json.Unmarshal(ev.Payload, &p)
	if _, ok := p.Changes["title"]; ok || len(p.Changes) != 4 || p.Version != 2 {
		t.Fatalf("payload = %s, want body_md, priority, cycle_id and parent_item_id only", ev.Payload)
	}

	// Clearing with null.
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item2, "fields": map[string]any{"cycle_id": nil, "parent_item_id": nil}}))
	if it := env.item(t, item2).Item; it.CycleID != nil || it.ParentItemID != nil {
		t.Fatalf("item = %+v", it)
	}
	// Nothing to change: no event, no new version.
	res := decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item2, "fields": map[string]any{"title": "Child"}}))
	if it := env.item(t, item2).Item; it.Version != 3 || res.Seq != env.lastEvent(t, "item.updated").Seq {
		t.Fatalf("no-op changed the item: %+v", it)
	}
}

func TestUpdateItemFields_Rejections(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "Parent"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "Child", "parent_item_id": item1}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item3, "project_id": otherProj, "title": "Elsewhere"}))

	tests := []struct {
		name   string
		item   string
		fields map[string]any
		status int
		reason string
	}{
		{"own parent", item1, map[string]any{"parent_item_id": item1}, 422, "item.parent_cycle"},
		{"descendant as parent", item1, map[string]any{"parent_item_id": item2}, 422, "item.parent_cycle"},
		{"parent in another project", item1, map[string]any{"parent_item_id": item3}, 422, "item.parent_not_found"},
		{"cycle of another project", item3, map[string]any{"cycle_id": cycle1}, 422, "cycle.not_in_project"},
		{"blank title", item1, map[string]any{"title": "  "}, 400, "mutation.args_invalid"},
		{"unknown item", "0193a5e0-0000-7000-8000-00000000f1ff", map[string]any{"priority": 1}, 404, "item.not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.send(t, "updateItemFields", map[string]any{"item_id": tt.item, "fields": tt.fields}), tt.status, tt.reason)
		})
	}
}

func TestUpdateItemFields_ConflictsPerField(t *testing.T) {
	env := newItemsEnv(t)
	grace := env.colleague(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "One"}))
	decodeResult(t, env.sendAs(t, grace, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"title": "Two"}}))

	// Another field, based on version 1: no conflict.
	if res := decodeResult(t, env.sendAs(t, grace, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"priority": 3}}, 1)); res.Status != "applied" {
		t.Fatalf("result = %+v", res)
	}
	// The title, based on version 1: conflict with the current title.
	res := decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"title": "Three", "priority": 2}}, 1))
	var current map[string]any
	_ = json.Unmarshal(res.Current, &current)
	if res.Status != "conflict" || current["title"] != "Two" || current["version"] != float64(3) {
		t.Fatalf("result = %+v current %v", res, current)
	}
	if _, ok := current["priority"]; !ok {
		t.Fatalf("current = %v, want priority too since it changed after version 1", current)
	}
	if it := env.item(t, item1).Item; it.Title != "Two" || it.Priority != 3 {
		t.Fatalf("conflict changed the item: %+v", it)
	}
}

func TestLabels_AddAndRemove(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x"}))

	decodeResult(t, env.send(t, "addLabel", map[string]any{"item_id": item1, "label_id": labelBug}))
	if it := env.item(t, item1).Item; !slices.Equal(it.LabelIDs, []string{labelBug}) || it.Version != 2 {
		t.Fatalf("item = %+v", it)
	}
	ev := env.lastEvent(t, "item.updated")
	var p struct {
		Changes map[string]map[string][]string `json:"changes"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	if !slices.Equal(p.Changes["label_ids"]["added"], []string{labelBug}) {
		t.Fatalf("payload = %s", ev.Payload)
	}

	// Adding it again is applied without an event, even with an old base.
	before := ev.Seq
	decodeResult(t, env.send(t, "addLabel", map[string]any{"item_id": item1, "label_id": labelBug}, 1))
	if env.lastEvent(t, "item.updated").Seq != before || env.item(t, item1).Item.Version != 2 {
		t.Fatal("adding a present label changed the item")
	}

	decodeResult(t, env.send(t, "removeLabel", map[string]any{"item_id": item1, "label_id": labelBug}))
	if it := env.item(t, item1).Item; len(it.LabelIDs) != 0 {
		t.Fatalf("labels = %v", it.LabelIDs)
	}
	ev = env.lastEvent(t, "item.updated")
	_ = json.Unmarshal(ev.Payload, &p)
	if !slices.Equal(p.Changes["label_ids"]["removed"], []string{labelBug}) {
		t.Fatalf("payload = %s", ev.Payload)
	}
	decodeResult(t, env.send(t, "removeLabel", map[string]any{"item_id": item1, "label_id": labelBug}))

	assertProblem(t, env.send(t, "addLabel", map[string]any{"item_id": item1, "label_id": labelOther}), 422, "label.not_in_project")
	assertProblem(t, env.send(t, "removeLabel", map[string]any{"item_id": item1, "label_id": labelOther}), 422, "label.not_in_project")
	assertProblem(t, env.send(t, "addLabel", map[string]any{"item_id": item1, "label_id": "0193a5e0-0000-7000-8000-00000000f3ff"}), 404, "label.not_found")
}

// A client's queued mutations all carry the version it last saw, so its own
// earlier changes must not count as conflicts.
func TestOwnChangesDoNotConflict(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "One"}))

	steps := []struct {
		name string
		args map[string]any
	}{
		{"setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["todo"]}},
		{"setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}},
		{"updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"title": "Two"}}},
		{"updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"title": "Three"}}},
		{"deleteItem", map[string]any{"item_id": item1}},
	}
	for _, s := range steps {
		if res := decodeResult(t, env.send(t, s.name, s.args, 1)); res.Status != "applied" {
			t.Fatalf("%s %v based on version 1 = %+v, want applied", s.name, s.args, res)
		}
	}
	if ev := env.lastEvent(t, "item.deleted"); ev.Subject.ID != item1 {
		t.Fatalf("item.deleted = %+v", ev)
	}
}

// A removal queued before someone else deleted the thing, or the item it
// belonged to, already holds, so it is applied without an event.
func TestRemovalsAfterADeleteAreApplied(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	env.token = env.issue(t, testHumanID, "", "projects:write", "projects:read", "items:write", "items:read", "comments:write", "attachments:write")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x"}))
	decodeResult(t, env.send(t, "addLabel", map[string]any{"item_id": item1, "label_id": labelBug}))
	decodeResult(t, env.send(t, "deleteLabel", map[string]any{"label_id": labelBug}))
	decodeResult(t, env.send(t, "removeLabel", map[string]any{"item_id": item1, "label_id": labelBug}))

	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": comment1, "item_id": item1, "body_md": "hi"}))
	decodeResult(t, env.send(t, "addAttachment", map[string]any{"attachment_id": attachment1, "item_id": item1, "url": "https://x.example/a", "name": "a"}))
	decodeResult(t, env.send(t, "deleteItem", map[string]any{"item_id": item1}))
	before := env.lastEvent(t, "item.deleted").Seq
	decodeResult(t, env.send(t, "deleteComment", map[string]any{"comment_id": comment1}))
	decodeResult(t, env.send(t, "removeAttachment", map[string]any{"attachment_id": attachment1}))
	after, err := env.db.EventsAfter(context.Background(), before, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 0 {
		t.Fatalf("events after the item was deleted: %s", after[0].Type)
	}
}
