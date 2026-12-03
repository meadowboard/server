package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/events"
	"github.com/meadowboard/server/internal/system"
	"github.com/meadowboard/server/internal/webhooks"
)

// fakeReceiver records webhook requests and answers them with the next
// queued response, or 200.
type fakeReceiver struct {
	requests []webhooks.Request
	answers  []webhooks.Response
	err      error
}

func (f *fakeReceiver) Send(_ context.Context, req webhooks.Request) (webhooks.Response, error) {
	f.requests = append(f.requests, req)
	if f.err != nil {
		return webhooks.Response{}, f.err
	}
	if len(f.answers) == 0 {
		return webhooks.Response{Status: http.StatusOK}, nil
	}
	a := f.answers[0]
	f.answers = f.answers[1:]
	return a, nil
}

const (
	hookedItem       = "0193a5e0-0000-7000-8000-00000000f601"
	hookedHiddenItem = "0193a5e0-0000-7000-8000-00000000f602"
	hookedLater      = "0193a5e0-0000-7000-8000-00000000f603"
)

func (e *appsEnv) deliverer(receiver *fakeReceiver) func(t *testing.T) {
	d := &events.WebhookDeliverer{Key: e.api.opts.SecretKey, Sender: receiver, IDs: system.UUIDv7{}, Now: e.clock.Now,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Jitter: func() float64 { return 0 }}
	return func(t *testing.T) {
		t.Helper()
		if err := d.DeliverWorkspace(t.Context(), testWorkspaceID, e.db); err != nil {
			t.Fatal(err)
		}
	}
}

// later advances the clock, and gives the owner a new token, since tokens
// expire after an hour.
func (e *appsEnv) later(t *testing.T, d time.Duration) {
	t.Helper()
	e.clock.Advance(d)
	e.token = e.issue(t, testHumanID, "", "projects:write", "projects:read", "items:write", "items:read", "confidential:read")
}

func TestWebhooks_DeliverSignedEventsTheAppMaySee(t *testing.T) {
	env := newAppsEnv(t)
	receiver := &fakeReceiver{}
	deliver := env.deliverer(receiver)
	files := env.install(t, filesManifestURL, "items:read")

	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": hookedItem, "project_id": newProject, "title": "Attach the invoice"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": hookedHiddenItem, "project_id": newProject, "title": "Layoffs", "confidential": true}))
	// The manifest subscribes to item.created only.
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": hookedItem, "fields": map[string]any{"title": "Attach both invoices"}}))
	deliver(t)

	if len(receiver.requests) != 1 {
		t.Fatalf("delivered %d requests, want only the visible item.created", len(receiver.requests))
	}
	req := receiver.requests[0]
	var body struct {
		ID      string `json:"id"`
		Seq     int64  `json:"seq"`
		Type    string `json:"type"`
		Subject struct {
			ID string `json:"id"`
		} `json:"subject"`
		WorkspaceID string `json:"workspace_id"`
	}
	if err := json.Unmarshal(req.Body, &body); err != nil {
		t.Fatal(err)
	}
	if req.URL != "https://files.example.com/hooks/meadowboard" || req.ID != body.ID || body.Type != "item.created" || body.Subject.ID != hookedItem ||
		body.WorkspaceID != testWorkspaceID || len(req.Secrets) != 1 || req.Secrets[0] != files.WebhookSecret.Secret ||
		req.Header.Get("Meadowboard-Event-Type") != "item.created" || req.Header.Get("Meadowboard-Delivery-Attempt") != "1" ||
		req.Header.Get("Meadowboard-Workspace-Id") != testWorkspaceID || !req.At.Equal(env.clock.Now()) {
		t.Fatalf("request = %+v %s", req, req.Body)
	}
	// Nothing is delivered twice.
	deliver(t)
	if len(receiver.requests) != 1 {
		t.Fatalf("delivered again: %d requests", len(receiver.requests))
	}

	// During a rotation's grace period, deliveries carry both signatures.
	rec := env.session(t, "admin", http.MethodPost, "/v1/apps/"+files.AppID+"/webhook/secret", "")
	var rotated webhookSecretJSON
	_ = json.Unmarshal(rec.Body.Bytes(), &rotated)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": hookedLater, "project_id": newProject, "title": "Later"}))
	deliver(t)
	if got := receiver.requests[len(receiver.requests)-1].Secrets; len(got) != 2 || got[0] != rotated.Secret || got[1] != files.WebhookSecret.Secret {
		t.Fatalf("secrets = %v", got)
	}
}

func TestWebhooks_RetryThenDisable(t *testing.T) {
	env := newAppsEnv(t)
	receiver := &fakeReceiver{err: errors.New("connection refused")}
	deliver := env.deliverer(receiver)
	files := env.install(t, filesManifestURL, "items:read")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": hookedItem, "project_id": newProject, "title": "Retry me"}))

	// Failed attempts follow the schedule: 5 seconds, then 5 minutes.
	deliver(t)
	env.later(t, 4*time.Second)
	deliver(t)
	if len(receiver.requests) != 1 {
		t.Fatalf("retried too early: %d", len(receiver.requests))
	}
	env.later(t, time.Second)
	deliver(t)
	if len(receiver.requests) != 2 || receiver.requests[1].Header.Get("Meadowboard-Delivery-Attempt") != "2" || receiver.requests[1].ID != receiver.requests[0].ID {
		t.Fatalf("second attempt = %d requests", len(receiver.requests))
	}
	env.later(t, 5*time.Minute)
	// Retry-After delays the next attempt.
	receiver.err = nil
	receiver.answers = []webhooks.Response{{Status: http.StatusTooManyRequests, RetryAfter: time.Hour}}
	deliver(t)
	env.later(t, 59*time.Minute)
	deliver(t)
	if len(receiver.requests) != 3 {
		t.Fatalf("Retry-After ignored: %d requests", len(receiver.requests))
	}
	env.later(t, time.Minute)
	deliver(t)
	if len(receiver.requests) != 4 {
		t.Fatalf("after Retry-After: %d requests", len(receiver.requests))
	}

	// 410 Gone disables the subscription.
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": hookedLater, "project_id": newProject, "title": "Gone"}))
	receiver.answers = []webhooks.Response{{Status: http.StatusGone}}
	deliver(t)
	app, err := env.db.GetInstalledApp(t.Context(), files.AppID)
	if err != nil || app.Webhook.Enabled || app.Webhook.DisabledReason == nil || *app.Webhook.DisabledReason != "gone" {
		t.Fatalf("webhook = %+v, %v", app.Webhook, err)
	}
	if got := strings.Join(env.eventTypes(t, files.AppID), ","); !strings.HasSuffix(got, ",app.webhook_disabled") {
		t.Fatalf("events = %s", got)
	}
	// Nothing more is sent, and events while it is disabled are never
	// delivered.
	n := len(receiver.requests)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": "0193a5e0-0000-7000-8000-00000000f604", "project_id": newProject, "title": "Missed"}))
	env.later(t, 24*time.Hour)
	deliver(t)
	if len(receiver.requests) != n {
		t.Fatalf("sent %d requests to a disabled subscription", len(receiver.requests)-n)
	}
}

func TestWebhooks_DisableAfterFiveDaysOfFailures(t *testing.T) {
	env := newAppsEnv(t)
	receiver := &fakeReceiver{answers: []webhooks.Response{{Status: http.StatusInternalServerError}}}
	deliver := env.deliverer(receiver)
	files := env.install(t, filesManifestURL, "items:read")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": hookedItem, "project_id": newProject, "title": "First"}))
	deliver(t)
	// A later event fails too, five days after the first failure.
	env.later(t, 5*24*time.Hour)
	receiver.answers = []webhooks.Response{{Status: http.StatusInternalServerError}, {Status: http.StatusInternalServerError}}
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": hookedLater, "project_id": newProject, "title": "Second"}))
	deliver(t)
	app, _ := env.db.GetInstalledApp(t.Context(), files.AppID)
	if app.Webhook.Enabled || app.Webhook.DisabledReason == nil || *app.Webhook.DisabledReason != "failing" {
		t.Fatalf("webhook = %+v", app.Webhook)
	}
	// Enabling it starts the count again.
	if rec := env.session(t, "admin", http.MethodPost, "/v1/apps/"+files.AppID+"/webhook/enable", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("enable = %d %s", rec.Code, rec.Body)
	}
	receiver.answers = nil
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": "0193a5e0-0000-7000-8000-00000000f604", "project_id": newProject, "title": "Third"}))
	n := len(receiver.requests)
	deliver(t)
	if len(receiver.requests) != n+1 {
		t.Fatalf("after enabling: %d requests", len(receiver.requests)-n)
	}
}
