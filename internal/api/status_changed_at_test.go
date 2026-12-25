package api

import (
	"encoding/json"
	"testing"
	"time"
)

func TestItemStatusChangedAt(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	created := env.clock.Now()
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x", "status_id": env.statuses["todo"]}))
	if got := env.item(t, item1).Item.StatusChangedAt; !got.Equal(created) {
		t.Fatalf("new item: status_changed_at = %v, want %v", got, created)
	}
	var createdEvent struct {
		Item struct {
			StatusChangedAt time.Time `json:"status_changed_at"`
		} `json:"item"`
	}
	_ = json.Unmarshal(env.lastEvent(t, "item.created").Payload, &createdEvent)
	if !createdEvent.Item.StatusChangedAt.Equal(created) {
		t.Fatalf("item.created: status_changed_at = %v", createdEvent.Item.StatusChangedAt)
	}

	// Other changes leave it alone.
	env.clock.Advance(time.Minute)
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"title": "y"}}))
	if got := env.item(t, item1).Item.StatusChangedAt; !got.Equal(created) {
		t.Fatalf("after a title change: %v", got)
	}

	// A new status: the item enters it now, and the event says so.
	env.clock.Advance(time.Minute)
	moved := env.clock.Now()
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["in_progress"]}))
	if got := env.item(t, item1).Item.StatusChangedAt; !got.Equal(moved) {
		t.Fatalf("after setStatus: %v, want %v", got, moved)
	}
	var p struct {
		Changes map[string]struct{ From, To any } `json:"changes"`
	}
	_ = json.Unmarshal(env.lastEvent(t, "item.updated").Payload, &p)
	change := p.Changes["status_changed_at"]
	if change.From != created.UTC().Format(time.RFC3339Nano) || change.To != moved.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("change = %+v", change)
	}

	// The status it already has: no change at all.
	env.clock.Advance(time.Minute)
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["in_progress"]}))
	if got := env.item(t, item1).Item.StatusChangedAt; !got.Equal(moved) {
		t.Fatalf("after setting the same status: %v", got)
	}

	// A deleted status's items move to its replacement and keep their time.
	decodeResult(t, env.send(t, "createStatus", map[string]any{"status_id": statusQA, "project_id": newProject, "name": "QA", "category": "in_progress"}))
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": statusQA}))
	entered := env.clock.Now()
	env.clock.Advance(time.Minute)
	decodeResult(t, env.send(t, "deleteStatus", map[string]any{"status_id": statusQA, "replacement_status_id": env.statuses["in_progress"]}))
	if got := env.item(t, item1).Item.StatusChangedAt; !got.Equal(entered) {
		t.Fatalf("after deleting its status: %v, want %v", got, entered)
	}
	p.Changes = nil
	_ = json.Unmarshal(env.lastEvent(t, "item.updated").Payload, &p)
	if _, ok := p.Changes["status_changed_at"]; ok {
		t.Fatalf("deleteStatus payload = %+v", p.Changes)
	}

	// Moving to another project changes the status, so the time too.
	env.clock.Advance(time.Minute)
	decodeResult(t, env.send(t, "moveItem", map[string]any{"item_id": item1, "project_id": otherProj}))
	if got := env.item(t, item1).Item.StatusChangedAt; !got.Equal(env.clock.Now()) {
		t.Fatalf("after moving to another project: %v", got)
	}
	p.Changes = nil
	_ = json.Unmarshal(env.lastEvent(t, "item.updated").Payload, &p)
	if _, ok := p.Changes["status_changed_at"]; !ok {
		t.Fatalf("moveItem payload = %+v", p.Changes)
	}
}
