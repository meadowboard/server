package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/store"
)

func (e *itemsEnv) today() time.Time {
	now := e.clock.Now()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

func (e *itemsEnv) dayFromToday(days int) string {
	return e.today().AddDate(0, 0, days).Format(time.DateOnly)
}

func weekly() map[string]any { return map[string]any{"frequency": "weekly", "interval": 1} }

func TestSetItemRecurrence_NeedsADueDayAndRecordsTheRule(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "Weekly report"}))
	assertProblem(t, env.send(t, "setItemRecurrence", map[string]any{"item_id": item1, "recurrence": weekly()}), 422, "item.recurrence_needs_due_day")
	assertProblem(t, env.send(t, "setItemRecurrence", map[string]any{"item_id": item1, "recurrence": map[string]any{"frequency": "hourly"}}), 400, "mutation.args_invalid")

	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"due_on": env.dayFromToday(3)}}))
	decodeResult(t, env.send(t, "setItemRecurrence", map[string]any{"item_id": item1, "recurrence": map[string]any{"frequency": "monthly"}}))
	want := store.Recurrence{Frequency: "monthly", Interval: 1, AnchorOn: env.dayFromToday(3)}
	if r := env.item(t, item1).Item.Recurrence; r == nil || *r != want {
		t.Fatalf("recurrence = %+v, want %+v", r, want)
	}
	ev := env.lastEvent(t, "item.updated")
	var p struct {
		Changes map[string]struct {
			From, To *store.Recurrence
		} `json:"changes"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	if c := p.Changes["recurrence"]; c.From != nil || c.To == nil || *c.To != want {
		t.Fatalf("changes = %s", ev.Payload)
	}
	// The same rule again changes nothing.
	seq := ev.Seq
	decodeResult(t, env.send(t, "setItemRecurrence", map[string]any{"item_id": item1, "recurrence": map[string]any{"frequency": "monthly", "interval": 1}}))
	if env.lastEvent(t, "item.updated").Seq != seq {
		t.Fatal("setting the same rule wrote an event")
	}

	// A new due day moves the anchor; clearing it stops the repeating.
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"due_on": env.dayFromToday(5)}}))
	if r := env.item(t, item1).Item.Recurrence; r == nil || r.AnchorOn != env.dayFromToday(5) {
		t.Fatalf("recurrence after moving the due day = %+v", r)
	}
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"due_on": nil}}))
	if r := env.item(t, item1).Item.Recurrence; r != nil {
		t.Fatalf("recurrence after clearing the due day = %+v", r)
	}
}

func TestSetItemRecurrence_DoneCreatesTheNextOccurrence(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createLabel", map[string]any{"label_id": autoLabel, "project_id": newProject, "name": "Ops", "color": "red"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "Weekly report", "body_md": "Send it.",
		"priority": 2, "label_ids": []string{autoLabel}, "estimate": 3, "start_on": env.dayFromToday(-2), "due_on": env.dayFromToday(0)}))
	decodeResult(t, env.send(t, "setItemRecurrence", map[string]any{"item_id": item1, "recurrence": weekly()}))
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}))

	if r := env.item(t, item1).Item.Recurrence; r != nil {
		t.Fatalf("the finished occurrence kept its recurrence: %+v", r)
	}
	created := env.lastEvent(t, "item.created")
	if created.ActorID != testHumanID || created.Mutation == nil || created.Mutation.Name != "setStatus" {
		t.Fatalf("item.created = %+v", created)
	}
	next := env.item(t, created.Subject.ID).Item
	wantRule := store.Recurrence{Frequency: "weekly", Interval: 1, AnchorOn: env.dayFromToday(0)}
	if next.Title != "Weekly report" || next.BodyMD != "Send it." || next.Priority != 2 || next.Estimate == nil || *next.Estimate != 3 ||
		len(next.LabelIDs) != 1 || next.LabelIDs[0] != autoLabel || next.StatusID != env.statuses["todo"] ||
		next.DueOn == nil || *next.DueOn != env.dayFromToday(7) || next.StartOn == nil || *next.StartOn != env.dayFromToday(5) ||
		next.Recurrence == nil || *next.Recurrence != wantRule || next.Number != 2 {
		t.Fatalf("next occurrence = %+v", next)
	}

	// Reopening and finishing the old one again creates nothing more.
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["todo"]}))
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}))
	if env.lastEvent(t, "item.created").Subject.ID != next.ID {
		t.Fatal("finishing the old occurrence again created another one")
	}
	// Cancelling the next one creates the one after.
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": next.ID, "status_id": env.statuses["cancelled"]}))
	third := env.item(t, env.lastEvent(t, "item.created").Subject.ID).Item
	if third.ID == next.ID || third.DueOn == nil || *third.DueOn != env.dayFromToday(14) {
		t.Fatalf("third occurrence = %+v", third)
	}
}

func TestSetItemRecurrence_AnOccurrenceFinishedLateIsNotOverdue(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "Water the plants", "due_on": env.dayFromToday(-10)}))
	decodeResult(t, env.send(t, "setItemRecurrence", map[string]any{"item_id": item1, "recurrence": weekly()}))
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}))
	next := env.item(t, env.lastEvent(t, "item.created").Subject.ID).Item
	// -10 + 7 = -3 is past; -10 + 14 = 4 is the first day not before today.
	if next.DueOn == nil || *next.DueOn != env.dayFromToday(4) {
		t.Fatalf("next due day = %v, want %s", next.DueOn, env.dayFromToday(4))
	}
}

func TestSetItemRecurrence_ConfidentialOccurrencesDontLeak(t *testing.T) {
	env := newItemsEnv(t)
	grace := env.colleague(t)
	const third = "0193a5e0-0000-7000-8000-00000000a0c3"
	if err := env.db.InTx(t.Context(), func(tx *store.Tx) error {
		return tx.InsertActor(t.Context(), store.Actor{ID: third, Kind: "human", AccountID: "0193a5e0-0000-7000-8000-00000000b0c3", DisplayName: "Ida", Status: "active"}, env.clock.Now())
	}); err != nil {
		t.Fatal(err)
	}
	env.api.opts.Directory.(fakeDirectory)["role:0193a5e0-0000-7000-8000-00000000b0c3"] = store.WorkspaceBySlug{Status: "member"}
	ida := env.issue(t, third, "", "items:read", "confidential:read")

	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "Payroll", "due_on": env.dayFromToday(1), "confidential": true}))
	decodeResult(t, env.send(t, "grantItemAccess", map[string]any{"item_id": item1, "actor_id": third}))
	decodeResult(t, env.send(t, "setItemRecurrence", map[string]any{"item_id": item1, "recurrence": map[string]any{"frequency": "monthly"}}))
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}))
	created := env.lastEvent(t, "item.created")
	next := env.item(t, created.Subject.ID).Item
	if !next.Confidential {
		t.Fatal("the next occurrence of a confidential item is not confidential")
	}
	granted := env.lastEvent(t, "item.access_granted")
	if granted.Subject.ID != next.ID {
		t.Fatalf("item.access_granted = %+v", granted)
	}
	// Ida keeps her access; Grace, a member without it, sees nothing.
	if rec := env.get("/v1/items/"+next.ID, "Bearer "+ida); rec.Code != http.StatusOK {
		t.Fatalf("Ida's get = %d", rec.Code)
	}
	if rec := env.get("/v1/items/"+next.ID, "Bearer "+grace); rec.Code != http.StatusNotFound {
		t.Fatalf("Grace's get = %d, want 404", rec.Code)
	}
	feed, _ := env.feed(t, grace, 100)
	for _, ev := range feed {
		if strings.HasSuffix(ev, " "+next.ID) {
			t.Fatalf("Grace's feed has %q about the confidential occurrence", ev)
		}
	}
}
