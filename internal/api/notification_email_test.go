package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/events"
	"github.com/meadowboard/server/internal/store"
)

// emailAccounts maps account ids to email addresses.
type emailAccounts map[string]string

func (f emailAccounts) GetAccount(_ context.Context, id string) (store.Account, error) {
	email, ok := f[id]
	if !ok {
		return store.Account{}, store.ErrNotFound
	}
	return store.Account{ID: id, Email: email, Locale: "en"}, nil
}

type notificationEmailEnv struct {
	*proposalsEnv
	mailer   *flakyMailer
	notifier *events.NotificationMailer
}

func newNotificationEmailEnv(t *testing.T) *notificationEmailEnv {
	t.Helper()
	env := newWatchEnv(t)
	m := &flakyMailer{}
	return &notificationEmailEnv{proposalsEnv: env, mailer: m, notifier: &events.NotificationMailer{
		Routes: oneWorkspace{env.db}, Pools: oneWorkspace{env.db}, Members: englishMembers{env.api.opts.Directory},
		Accounts: emailAccounts{reviewerAccount: "grace@example.org"}, Text: argsText{}, Mailer: m,
		WorkspaceURL: func(slug string) *url.URL { return &url.URL{Scheme: "https", Host: slug + ".example.com", Path: "/"} },
		Now:          env.clock.Now, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}}
}

// deliver runs the mailer once and returns what it sent.
func (e *notificationEmailEnv) deliver(t *testing.T) []string {
	t.Helper()
	e.mailer.sent = nil
	if err := e.notifier.Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range e.mailer.sent {
		out = append(out, m.To+"\n"+m.Subject+"\n"+m.Body)
	}
	return out
}

func TestNotificationEmail_UnreadAfterTenMinutes(t *testing.T) {
	env := newNotificationEmailEnv(t)
	decodeResult(t, env.send(t, "assign", map[string]any{"item_id": item1, "assignee_actor_id": reviewerID}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": pushComment1, "item_id": item1, "body_md": "Hi " + mention("Grace", reviewerID)}))
	// Grace watches now, but status changes are not emailed by default.
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}))

	if got := env.deliver(t); len(got) != 0 {
		t.Fatalf("emailed before 10 minutes: %v", got)
	}
	env.clock.Advance(11 * time.Minute)
	got := env.deliver(t)
	if len(got) != 1 {
		t.Fatalf("emails = %v", got)
	}
	m := env.mailer.sent[0]
	link := "url=https://acme.example.com/projects/"
	if m.To != "grace@example.org" || m.Language != "en" || !strings.Contains(m.Subject, "email.notifications.subject") ||
		!strings.Contains(m.Subject, "count=2") || !strings.Contains(m.Body, "more=0") ||
		!strings.Contains(m.Body, "reason=en push.reason.assigned") || !strings.Contains(m.Body, "reason=en push.reason.mentioned") ||
		strings.Contains(m.Body, "status_changed") || !strings.Contains(m.Body, link) || !strings.Contains(m.Body, "/items/"+item1) ||
		!strings.Contains(m.Body, "inbox=https://acme.example.com/inbox") ||
		!strings.Contains(m.Body, "preferences=https://acme.example.com/preferences") {
		t.Fatalf("email = %+v", m)
	}
	// Each notification is emailed once.
	env.clock.Advance(time.Hour)
	if got := env.deliver(t); len(got) != 0 {
		t.Fatalf("emailed again: %v", got)
	}
}

func TestNotificationEmail_ReadOrTurnedOffMeansNoEmail(t *testing.T) {
	env := newNotificationEmailEnv(t)
	decodeResult(t, env.send(t, "assign", map[string]any{"item_id": item1, "assignee_actor_id": reviewerID}))
	env.clock.Advance(5 * time.Minute)
	decodeResult(t, env.as(t, env.reviewer, "markNotificationsRead", map[string]any{"up_to": env.clock.Now().Format(time.RFC3339Nano)}))
	env.clock.Advance(6 * time.Minute)
	if got := env.deliver(t); len(got) != 0 {
		t.Fatalf("emailed a read notification: %v", got)
	}

	decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"email": map[string]any{"mentioned": false}}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": pushComment1, "item_id": item1, "body_md": "Hi " + mention("Grace", reviewerID)}))
	env.clock.Advance(11 * time.Minute)
	if got := env.deliver(t); len(got) != 0 {
		t.Fatalf("emailed a reason turned off: %v", got)
	}
	// Turning it back on later doesn't email what was already considered.
	decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"email": map[string]any{"mentioned": true}}))
	if got := env.deliver(t); len(got) != 0 {
		t.Fatalf("emailed late: %v", got)
	}
}

func TestNotificationEmail_RetriesWithinADay(t *testing.T) {
	env := newNotificationEmailEnv(t)
	env.mailer.failing = true
	decodeResult(t, env.send(t, "assign", map[string]any{"item_id": item1, "assignee_actor_id": reviewerID}))
	env.clock.Advance(11 * time.Minute)
	if got := env.deliver(t); len(got) != 0 {
		t.Fatalf("sent while failing: %v", got)
	}
	env.mailer.failing = false
	env.clock.Advance(time.Minute)
	if got := env.deliver(t); len(got) != 1 {
		t.Fatalf("not retried: %v", got)
	}

	// A notification that waited more than a day is never emailed.
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": pushComment1, "item_id": item1, "body_md": "Hi " + mention("Grace", reviewerID)}))
	env.clock.Advance(25 * time.Hour)
	if got := env.deliver(t); len(got) != 0 {
		t.Fatalf("emailed a day late: %v", got)
	}
}

// A confidential item is never described in an email, and a person who
// lost access before the email went out gets none.
func TestNotificationEmail_ConfidentialItemsDontLeak(t *testing.T) {
	env := newNotificationEmailEnv(t)
	decodeResult(t, env.send(t, "grantItemAccess", map[string]any{"item_id": item1, "actor_id": reviewerID}))
	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item1, "confidential": true, "embargo_until": nil}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": pushComment1, "item_id": item1, "body_md": "Secret " + mention("Grace", reviewerID)}))
	env.clock.Advance(11 * time.Minute)
	got := env.deliver(t)
	if len(got) != 1 || !strings.Contains(got[0], "email.notifications.line_generic") || !strings.Contains(got[0], "title=en push.generic") ||
		strings.Contains(got[0], "Secret") || strings.Contains(got[0], item1) || strings.Contains(got[0], "push.reason") {
		t.Fatalf("emailed = %v", got)
	}

	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": pushComment2, "item_id": item1, "body_md": "More " + mention("Grace", reviewerID)}))
	decodeResult(t, env.send(t, "revokeItemAccess", map[string]any{"item_id": item1, "actor_id": reviewerID}))
	env.clock.Advance(11 * time.Minute)
	if got := env.deliver(t); len(got) != 0 {
		t.Fatalf("emailed after access was revoked: %v", got)
	}
}

func TestNotificationEmail_Preferences(t *testing.T) {
	env := newWatchEnv(t)
	read := func() map[string]bool {
		t.Helper()
		var out struct {
			Email map[string]bool `json:"email"`
		}
		if code := env.getJSON(t, "/v1/notifications/preferences", env.reviewer, &out); code != http.StatusOK {
			t.Fatalf("preferences = %d", code)
		}
		return out.Email
	}
	defaults := map[string]bool{"mentioned": true, "assigned": true, "review_requested": true, "proposal_decided": false, "replied": true,
		"commented": false, "status_changed": false, "due_soon": false, "overdue": true, "project_update_posted": false,
		"change_set_waiting": true, "change_set_decided": false}
	if got := read(); !maps.Equal(got, defaults) {
		t.Fatalf("defaults = %v", got)
	}
	decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"email": map[string]any{"commented": true, "mentioned": false}}))
	want := maps.Clone(defaults)
	want["commented"], want["mentioned"] = true, false
	if got := read(); !maps.Equal(got, want) {
		t.Fatalf("after the change = %v", got)
	}
	// The push setting is untouched, and the event carries both.
	if got := env.pushPreferences(t, env.reviewer); !got["mentioned"] || got["commented"] {
		t.Fatalf("push = %v", got)
	}
	ev := env.lastEvent(t, "notification.preferences_changed")
	var payload struct {
		Push  map[string]bool `json:"push"`
		Email map[string]bool `json:"email"`
	}
	if err := json.Unmarshal(ev.Payload, &payload); err != nil || !maps.Equal(payload.Email, want) || !payload.Push["mentioned"] {
		t.Fatalf("payload = %s (%v)", ev.Payload, err)
	}
}
