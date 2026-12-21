package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/reminders"
	"github.com/meadowboard/server/internal/store"
)

// reminderEnv runs the due-date reminder writer against the test
// workspace, whose time zone is UTC.
type reminderEnv struct {
	*proposalsEnv
	writer *reminders.Writer
	today  time.Time // the test clock's day, at midnight UTC
}

func newReminderEnv(t *testing.T) *reminderEnv {
	t.Helper()
	env := newWatchEnv(t)
	now := env.clock.Now()
	return &reminderEnv{
		proposalsEnv: env,
		writer:       &reminders.Writer{Executor: env.api.Executor, Now: env.clock.Now, Log: slog.New(slog.NewTextHandler(io.Discard, nil))},
		today:        time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC),
	}
}

// at moves the clock to a time on the day that is days after today.
func (e *reminderEnv) at(t *testing.T, days, hour, minute int) {
	t.Helper()
	target := e.today.AddDate(0, 0, days).Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
	if d := target.Sub(e.clock.Now()); d > 0 {
		e.clock.Advance(d)
	} else if d < 0 {
		t.Fatalf("the clock can't go back to %s", target)
	}
}

func (e *reminderEnv) remind(t *testing.T) {
	t.Helper()
	if err := e.writer.RunWorkspace(t.Context(), testWorkspaceID, e.db); err != nil {
		t.Fatal(err)
	}
}

func (e *reminderEnv) day(days int) string {
	return e.today.AddDate(0, 0, days).Format(time.DateOnly)
}

// dueInbox is inbox with only the due-date notifications.
func (e *reminderEnv) dueInbox(t *testing.T, token string) []string {
	t.Helper()
	var out []string
	for _, n := range e.inbox(t, token, "") {
		if strings.HasPrefix(n, "due_soon ") || strings.HasPrefix(n, "overdue ") {
			out = append(out, n)
		}
	}
	return out
}

func (e *reminderEnv) eventsOfType(t *testing.T, eventType string) []store.Event {
	t.Helper()
	events, err := e.db.EventsAfter(t.Context(), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var out []store.Event
	for _, ev := range events {
		if ev.Type == eventType {
			out = append(out, ev)
		}
	}
	return out
}

func TestDueReminders_DueSoonAndOverdueOnce(t *testing.T) {
	env := newReminderEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "Finished early"}))
	for _, id := range []string{item1, item2} {
		decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": id, "fields": map[string]any{"due_on": env.day(2)}}))
		decodeResult(t, env.send(t, "assign", map[string]any{"item_id": id, "assignee_actor_id": reviewerID}))
	}
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item2, "status_id": env.statuses["done"]}))

	// Not before nine on the day before.
	env.at(t, 1, 8, 59)
	env.remind(t)
	grace, ada := env.inboxReader(t, reviewerID), env.inboxReader(t, testHumanID)
	if got := env.dueInbox(t, grace); len(got) != 0 {
		t.Fatalf("Grace's inbox before nine = %v", got)
	}

	// From nine, once, for the open item only, and only to its assignee.
	env.at(t, 1, 9, 0)
	env.remind(t)
	env.remind(t)
	grace = env.inboxReader(t, reviewerID)
	if got := env.dueInbox(t, grace); !slices.Equal(got, []string{"due_soon item.due_soon"}) {
		t.Fatalf("Grace's inbox = %v", got)
	}
	if got := env.dueInbox(t, ada); len(got) != 0 {
		t.Fatalf("Ada's inbox = %v", got)
	}
	soon := env.eventsOfType(t, "item.due_soon")
	if len(soon) != 1 {
		t.Fatalf("item.due_soon events = %d, want 1", len(soon))
	}
	ev := soon[0]
	var payload struct {
		DueOn string `json:"due_on"`
	}
	_ = json.Unmarshal(ev.Payload, &payload)
	// Attributed to whoever set the due day, with no mutation.
	if ev.Subject.ID != item1 || ev.ActorID != testHumanID || ev.OnBehalfOfID != testHumanID || ev.Mutation != nil || payload.DueOn != env.day(2) {
		t.Fatalf("item.due_soon = %+v, payload %s", ev, ev.Payload)
	}
	if it, err := env.db.GetItem(t.Context(), store.Viewer{ActorID: testHumanID, PrincipalID: testHumanID, Role: "owner", AllScopes: true, Now: env.clock.Now()}, item1); err != nil || it.Version != 3 {
		t.Fatalf("item version = %d (%v); a reminder changes nothing", it.Version, err)
	}

	// The day after the due day: overdue, once.
	env.at(t, 3, 9, 30)
	env.remind(t)
	env.remind(t)
	grace = env.inboxReader(t, reviewerID)
	if got := env.dueInbox(t, grace); !slices.Equal(got, []string{"overdue item.overdue", "due_soon item.due_soon"}) {
		t.Fatalf("Grace's inbox = %v", got)
	}
	if n := len(env.eventsOfType(t, "item.overdue")); n != 1 {
		t.Fatalf("item.overdue events = %d, want 1", n)
	}

	// Two days late is no longer the day after: nothing more.
	env.at(t, 4, 10, 0)
	env.remind(t)
	if n := len(env.eventsOfType(t, "item.overdue")); n != 1 {
		t.Fatalf("item.overdue events = %d, want 1", n)
	}
}

func TestDueReminders_ANewDueDayRemindsAgain(t *testing.T) {
	env := newReminderEnv(t)
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"due_on": env.day(1)}}))
	env.at(t, 0, 9, 0)
	env.remind(t)
	// Moved to the next day: due for its own reminder; moved back: not
	// again.
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"due_on": env.day(2)}}))
	env.at(t, 1, 9, 0)
	env.remind(t)
	if n := len(env.eventsOfType(t, "item.due_soon")); n != 2 {
		t.Fatalf("item.due_soon events = %d, want 2", n)
	}
	// A due day set on the day itself gets no due_soon.
	env.at(t, 2, 12, 0)
	env.remind(t)
	if n := len(env.eventsOfType(t, "item.due_soon")); n != 2 {
		t.Fatalf("item.due_soon events = %d, want 2", n)
	}
}

func TestDueReminders_Recipients(t *testing.T) {
	env := newReminderEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "For the agent"}))
	// Unassigned: its watchers, including Ada, who set the due day
	// herself; a reminder is nobody's change.
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"due_on": env.day(1)}}))
	decodeResult(t, env.as(t, env.reviewer, "addComment", map[string]any{"comment_id": notifyComment1, "item_id": item1, "body_md": "Watching"}))
	// Assigned to an agent: the agent's owner, Ada, and not the watchers.
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item2, "fields": map[string]any{"due_on": env.day(1)}}))
	decodeResult(t, env.as(t, env.reviewer, "addComment", map[string]any{"comment_id": notifyComment2, "item_id": item2, "body_md": "Watching too"}))
	decodeResult(t, env.send(t, "assign", map[string]any{"item_id": item2, "assignee_actor_id": testAgentID}))

	env.at(t, 0, 9, 0)
	env.remind(t)
	ada, grace := env.inboxReader(t, testHumanID), env.inboxReader(t, reviewerID)
	if got := env.dueInbox(t, ada); !slices.Equal(got, []string{"due_soon item.due_soon", "due_soon item.due_soon"}) {
		t.Fatalf("Ada's inbox = %v", got)
	}
	var list notificationList
	env.getJSON(t, "/v1/notifications", grace, &list)
	var items []string
	for _, n := range list.Notifications {
		if n.Reason == "due_soon" {
			items = append(items, *n.ItemID)
		}
	}
	if !slices.Equal(items, []string{item1}) {
		t.Fatalf("Grace's due_soon notifications are about %v", items)
	}
}

func TestDueReminders_ConfidentialItemsDontLeak(t *testing.T) {
	env := newReminderEnv(t)
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"due_on": env.day(1)}}))
	decodeResult(t, env.as(t, env.reviewer, "addComment", map[string]any{"comment_id": notifyComment1, "item_id": item1, "body_md": "Watching"}))
	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item1, "confidential": true, "embargo_until": nil}))

	env.at(t, 0, 9, 0)
	env.remind(t)
	grace := env.inboxReader(t, reviewerID)
	if got := env.dueInbox(t, grace); len(got) != 0 {
		t.Fatalf("Grace's inbox = %v, want nothing", got)
	}
	feed, _ := env.feed(t, grace, 100)
	if slices.ContainsFunc(feed, func(s string) bool { return strings.HasPrefix(s, "item.due_soon ") }) {
		t.Fatalf("Grace's feed = %v", feed)
	}
	if got := env.dueInbox(t, env.inboxReader(t, testHumanID)); !slices.Equal(got, []string{"due_soon item.due_soon"}) {
		t.Fatalf("Ada's inbox = %v", got)
	}
}

func TestDueReminders_ArchivedItemsAndTheWorkspaceTimeZone(t *testing.T) {
	env := newReminderEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "Archived"}))
	for _, id := range []string{item1, item2} {
		decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": id, "fields": map[string]any{"due_on": env.day(2)}}))
	}
	decodeResult(t, env.send(t, "archiveItem", map[string]any{"item_id": item2}))
	if err := env.db.InTx(t.Context(), func(tx *store.Tx) error {
		s, err := env.db.Settings(t.Context())
		if err != nil {
			return err
		}
		s.Timezone = "Pacific/Kiritimati" // UTC+14
		_, err = tx.UpdateSettings(t.Context(), s, env.clock.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// 19:00 UTC is 09:00 the next day in Kiritimati: the day before the
	// due day there.
	env.at(t, 0, 19, 0)
	env.remind(t)
	soon := env.eventsOfType(t, "item.due_soon")
	if len(soon) != 1 || soon[0].Subject.ID != item1 {
		t.Fatalf("item.due_soon events = %+v", soon)
	}
}
