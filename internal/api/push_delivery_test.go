package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/events"
	"github.com/meadowboard/server/internal/push"
	"github.com/meadowboard/server/internal/store"
)

const pushComment1 = "0193a5e0-0000-7000-8000-00000000f7b1"
const pushComment2 = "0193a5e0-0000-7000-8000-00000000f7b2"

// fakeSender records pushes and answers with result.
type fakeSender struct {
	result push.Result
	sent   []push.Message
}

func (f *fakeSender) Send(_ context.Context, m push.Message) (push.Result, error) {
	f.sent = append(f.sent, m)
	return f.result, nil
}

type oneWorkspace struct{ db *store.DB }

func (o oneWorkspace) ListMigratableWorkspaces(context.Context) ([]store.WorkspaceRoute, error) {
	return []store.WorkspaceRoute{{ID: "ws", Slug: "acme"}}, nil
}

func (o oneWorkspace) Get(context.Context, string, string) (*store.DB, error) { return o.db, nil }

type englishMembers struct{ dir WorkspaceDirectory }

func (m englishMembers) GetMemberLocale(ctx context.Context, ws, account string) (store.MemberLocale, error) {
	role, err := m.dir.GetMemberRole(ctx, ws, account)
	return store.MemberLocale{Role: role, Locale: "en"}, err
}

type catalogStub struct{}

func (catalogStub) Message(lang, key string) string { return lang + ":" + key }

type pushPayloadJSON struct {
	NotificationID string `json:"notification_id"`
	WorkspaceID    string `json:"workspace_id"`
	Reason         string `json:"reason"`
	Item           *struct {
		ID    string `json:"id"`
		Ref   string `json:"ref"`
		Title string `json:"title"`
	} `json:"item"`
	ChangeSet *struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	} `json:"change_set"`
	Project *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"project"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

type pushEnv struct {
	*proposalsEnv
	sender    *fakeSender
	deliverer *events.PushDeliverer
}

// newPushDeliveryEnv has Grace (reviewerID) register one device.
func newPushDeliveryEnv(t *testing.T) *pushEnv {
	t.Helper()
	env := newWatchEnv(t)
	key, err := push.NewPrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	if env.api.opts.VAPID, err = push.ParseVAPID(key, "mailto:ops@example.org"); err != nil {
		t.Fatal(err)
	}
	if rec := env.asPerson(t, reviewerID, env.api.createPushSubscription, http.MethodPost, "/v1/push-subscriptions",
		subscriptionBody(t, "https://push.example.org/send/grace", "Phone")); rec.Code != http.StatusCreated {
		t.Fatalf("register = %d %s", rec.Code, rec.Body)
	}
	sender := &fakeSender{}
	return &pushEnv{proposalsEnv: env, sender: sender, deliverer: &events.PushDeliverer{
		Routes: oneWorkspace{env.db}, Pools: oneWorkspace{env.db}, Members: englishMembers{env.api.opts.Directory},
		Messages: catalogStub{}, Sender: sender, Now: env.clock.Now, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}}
}

// deliver runs the deliverer once and returns the payloads it sent.
func (e *pushEnv) deliver(t *testing.T) []pushPayloadJSON {
	t.Helper()
	e.sender.sent = nil
	if err := e.deliverer.Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}
	var out []pushPayloadJSON
	for _, m := range e.sender.sent {
		var p pushPayloadJSON
		if err := json.Unmarshal(m.Payload, &p); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

func TestPushDelivery_SendsWhatPreferencesAllow(t *testing.T) {
	env := newPushDeliveryEnv(t)
	decodeResult(t, env.send(t, "assign", map[string]any{"item_id": item1, "assignee_actor_id": reviewerID}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": pushComment1, "item_id": item1, "body_md": "Hi " + mention("Grace", reviewerID)}))
	// Grace watches now that she is assigned, but status changes are not
	// pushed by default.
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}))

	got := env.deliver(t)
	var reasons []string
	for _, p := range got {
		reasons = append(reasons, p.Reason)
		if p.Item == nil || p.Item.ID != item1 || p.Item.Title != "x" || !strings.HasSuffix(p.Item.Ref, "-1") ||
			p.Title != p.Item.Ref+" x" || p.Body != "en:push.reason."+p.Reason || p.WorkspaceID != "ws" || p.NotificationID == "" {
			t.Fatalf("payload = %+v", p)
		}
	}
	if !slices.Equal(reasons, []string{"assigned", "mentioned"}) {
		t.Fatalf("pushed reasons = %v", reasons)
	}
	m := env.sender.sent[0]
	if m.Endpoint != "https://push.example.org/send/grace" || m.Topic != push.TopicFor(item1) || m.Urgency != "high" || m.TTL != 24*time.Hour {
		t.Fatalf("message = %+v", m)
	}
	subs, err := env.db.ListPushSubscriptions(t.Context(), reviewerID)
	if err != nil || len(subs) != 1 || subs[0].LastUsedAt == nil {
		t.Fatalf("subscriptions = %+v, %v", subs, err)
	}
	// Each push is sent once.
	if again := env.deliver(t); len(again) != 0 {
		t.Fatalf("sent again: %+v", again)
	}

	// With status changes switched on, they are pushed too.
	decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"push": map[string]any{"status_changed": true}}))
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["todo"]}))
	if got := env.deliver(t); len(got) != 1 || got[0].Reason != "status_changed" || env.sender.sent[0].Urgency != "normal" {
		t.Fatalf("pushed = %+v", got)
	}
}

func TestPushDelivery_NothingWhilePaused(t *testing.T) {
	env := newPushDeliveryEnv(t)
	decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"push_paused_until": env.clock.Now().Add(time.Hour)}))
	decodeResult(t, env.send(t, "assign", map[string]any{"item_id": item1, "assignee_actor_id": reviewerID}))
	if got := env.deliver(t); len(got) != 0 {
		t.Fatalf("pushed while paused: %+v", got)
	}
	// The notification still reaches the inbox.
	if n := env.unread(t, env.reviewer); n != 1 {
		t.Fatalf("unread = %d", n)
	}
	// Notifications from the pause are not pushed later; new ones are once it ends.
	env.clock.Advance(2 * time.Hour)
	env.token = env.issue(t, testHumanID, "", "projects:read", "items:read", "items:write", "comments:write", "confidential:read")
	if got := env.deliver(t); len(got) != 0 {
		t.Fatalf("pushed after the pause: %+v", got)
	}
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": pushComment1, "item_id": item1, "body_md": "Hi " + mention("Grace", reviewerID)}))
	if got := env.deliver(t); len(got) != 1 || got[0].Reason != "mentioned" {
		t.Fatalf("pushed after the pause ended: %+v", got)
	}
}

func TestPushDelivery_NothingInQuietHours(t *testing.T) {
	env := newPushDeliveryEnv(t)
	// A window around now on the clock of UTC+14, so the time zone decides, not UTC.
	zone, err := time.LoadLocation("Pacific/Kiritimati")
	if err != nil {
		t.Fatal(err)
	}
	local := env.clock.Now().In(zone)
	clock := func(d time.Duration) string { return local.Add(d).Format("15:04") }
	decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{
		"push_quiet_hours": map[string]any{"start": clock(-time.Hour), "end": clock(time.Hour), "time_zone": "Pacific/Kiritimati"},
	}))
	decodeResult(t, env.send(t, "assign", map[string]any{"item_id": item1, "assignee_actor_id": reviewerID}))
	if got := env.deliver(t); len(got) != 0 {
		t.Fatalf("pushed in quiet hours: %+v", got)
	}
	if n := env.unread(t, env.reviewer); n != 1 {
		t.Fatalf("unread = %d", n)
	}
	// Once the window is over, new notifications are pushed again.
	env.clock.Advance(90 * time.Minute)
	env.token = env.issue(t, testHumanID, "", "projects:read", "items:read", "items:write", "comments:write", "confidential:read")
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": pushComment1, "item_id": item1, "body_md": "Hi " + mention("Grace", reviewerID)}))
	if got := env.deliver(t); len(got) != 1 || got[0].Reason != "mentioned" {
		t.Fatalf("pushed after quiet hours: %+v", got)
	}
}

func TestPushDelivery_ChangeSets(t *testing.T) {
	env := newPushDeliveryEnv(t)
	dir := env.api.opts.Directory.(fakeDirectory)
	dir["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "admin"}
	dir["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "member"}
	ada := env.issue(t, testHumanID, "", "config:propose")
	steps := []any{map[string]any{"name": "updateWorkspaceSettings", "version": 1, "args": map[string]any{"fields": map[string]any{"timezone": "Europe/Prague"}}}}
	decodeResult(t, env.as(t, ada, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "Plan in Prague", "steps": steps}))

	got := env.deliver(t)
	if len(got) != 1 || got[0].Reason != "change_set_waiting" || got[0].Item != nil || got[0].ChangeSet == nil ||
		got[0].ChangeSet.ID != changeSetA || got[0].ChangeSet.Title != "Plan in Prague" || got[0].Title != "Plan in Prague" ||
		got[0].Body != "en:push.reason.change_set_waiting" {
		t.Fatalf("pushed = %+v", got)
	}
	if m := env.sender.sent[0]; m.Urgency != "high" || m.Topic != push.TopicFor(changeSetA) {
		t.Fatalf("message = %+v", m)
	}

	// Grace's own draft, made for her by her agent and discarded by another admin, tells her how it ended.
	dir["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}
	graceAgent := env.issue(t, testAgentID, reviewerID, "config:propose")
	decodeResult(t, env.as(t, graceAgent, "createChangeSet", map[string]any{"change_set_id": changeSetB, "title": "Plan in Berlin", "steps": steps}))
	decodeResult(t, env.as(t, env.issue(t, testHumanID, "", "config:propose", "projects:write"), "discardChangeSet", map[string]any{"change_set_id": changeSetB}))
	got = env.deliver(t)
	if len(got) != 1 || got[0].Reason != "change_set_decided" || got[0].Body != "en:push.reason.change_set_decided.discarded" ||
		got[0].ChangeSet == nil || got[0].ChangeSet.ID != changeSetB || env.sender.sent[0].Urgency != "normal" {
		t.Fatalf("pushed = %+v", got)
	}
}

func TestPushDelivery_ProjectUpdates(t *testing.T) {
	env := newPushDeliveryEnv(t)
	ada := env.issue(t, testHumanID, "", "projects:read", "projects:write")
	decodeResult(t, env.as(t, ada, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"lead_actor_id": reviewerID}}))
	decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"push": map[string]any{"project_update_posted": true}}))
	decodeResult(t, env.as(t, ada, "postProjectUpdate", map[string]any{"update_id": update1, "project_id": newProject, "health": "at_risk", "body_md": "Late."}))

	var detail projectDetailJSON
	env.getJSON(t, "/v1/projects/"+newProject, ada, &detail)
	got := env.deliver(t)
	if len(got) != 1 || got[0].Reason != "project_update_posted" || got[0].Item != nil || got[0].Project == nil ||
		got[0].Project.ID != newProject || got[0].Project.Name != detail.Project.Name || got[0].Title != detail.Project.Name ||
		got[0].Body != "en:push.reason.project_update_posted" {
		t.Fatalf("pushed = %+v", got)
	}
	if m := env.sender.sent[0]; m.Urgency != "normal" || m.Topic != push.TopicFor(newProject) {
		t.Fatalf("message = %+v", m)
	}
}

// A confidential item is never described in a push, and a person who lost
// access before the push went out gets none.
func TestPushDelivery_ConfidentialItemsDontLeak(t *testing.T) {
	env := newPushDeliveryEnv(t)
	decodeResult(t, env.send(t, "grantItemAccess", map[string]any{"item_id": item1, "actor_id": reviewerID}))
	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item1, "confidential": true, "embargo_until": nil}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": pushComment1, "item_id": item1, "body_md": "Secret " + mention("Grace", reviewerID)}))
	got := env.deliver(t)
	if len(got) != 1 || got[0].Item != nil || got[0].Reason != "" || got[0].Body != "" || got[0].Title != "en:push.generic" || got[0].NotificationID == "" {
		t.Fatalf("pushed = %+v", got)
	}
	if strings.Contains(string(env.sender.sent[0].Payload), "Secret") || strings.Contains(string(env.sender.sent[0].Payload), item1) {
		t.Fatalf("payload = %s", env.sender.sent[0].Payload)
	}

	// Mentioned again, then access is revoked before the push goes out.
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": pushComment2, "item_id": item1, "body_md": "More " + mention("Grace", reviewerID)}))
	decodeResult(t, env.send(t, "revokeItemAccess", map[string]any{"item_id": item1, "actor_id": reviewerID}))
	if got := env.deliver(t); len(got) != 0 {
		t.Fatalf("pushed after access was revoked: %+v", got)
	}
}

func TestPushDelivery_RetriesAndForgetsGoneDevices(t *testing.T) {
	env := newPushDeliveryEnv(t)
	decodeResult(t, env.send(t, "assign", map[string]any{"item_id": item1, "assignee_actor_id": reviewerID}))

	env.sender.result = push.Retry
	if got := env.deliver(t); len(got) != 1 {
		t.Fatalf("first attempt sent %d", len(got))
	}
	// Not due again until the backoff has passed.
	if got := env.deliver(t); len(got) != 0 {
		t.Fatalf("retried at once: %d", len(got))
	}
	env.clock.Advance(31 * time.Second)
	if got := env.deliver(t); len(got) != 1 {
		t.Fatalf("second attempt sent %d", len(got))
	}

	// The push service no longer knows the device: it is removed, and the
	// push is not tried again.
	env.sender.result = push.Gone
	env.clock.Advance(2 * time.Minute)
	if got := env.deliver(t); len(got) != 1 {
		t.Fatalf("third attempt sent %d", len(got))
	}
	if subs, err := env.db.ListPushSubscriptions(t.Context(), reviewerID); err != nil || len(subs) != 0 {
		t.Fatalf("subscriptions = %+v, %v", subs, err)
	}
	env.clock.Advance(time.Hour)
	if got := env.deliver(t); len(got) != 0 {
		t.Fatalf("sent to a removed device: %d", len(got))
	}

	// Without devices, nothing is pushed. (The
	// clock moved past the token's lifetime, so Ada signs in again.)
	env.token = env.issue(t, testHumanID, "", "items:read", "comments:write")
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": pushComment1, "item_id": item1, "body_md": mention("Grace", reviewerID)}))
	if got := env.deliver(t); len(got) != 0 {
		t.Fatalf("sent %d", len(got))
	}
}
