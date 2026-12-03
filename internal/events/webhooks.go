package events

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/secrets"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/webhooks"
	"github.com/meadowboard/server/internal/wire"
)

// Webhook delivery settings (specs/webhooks.md, Retries).
const (
	webhookLease    = 2 * time.Minute
	webhookAttempts = 8
	webhookBatch    = 100
	// webhookFailingLimit disables a subscription whose attempts have
	// failed for this long since the last success.
	webhookFailingLimit = 5 * 24 * time.Hour
	maxRetryAfter       = 10 * time.Hour
)

// webhookDelays are the waits after the first, second, … failed attempt.
var webhookDelays = []time.Duration{5 * time.Second, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 5 * time.Hour, 10 * time.Hour, 10 * time.Hour}

// webhookRetryDelay is the wait after the given failed attempt, with
// jitter in [-1, 1) scaling it by up to ±20%.
func webhookRetryDelay(attempts int, jitter float64) time.Duration {
	d := webhookDelays[min(max(attempts, 1), len(webhookDelays))-1]
	return d + time.Duration(float64(d)*0.2*jitter)
}

// randomJitter returns a uniform value in [-1, 1).
func randomJitter() float64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return float64(binary.BigEndian.Uint64(b[:])>>11)/float64(1<<53)*2 - 1
}

// WebhookSender sends one signed webhook. *webhooks.Sender implements it.
type WebhookSender interface {
	Send(ctx context.Context, req webhooks.Request) (webhooks.Response, error)
}

// WebhookDeliverer delivers every workspace's events to the apps that
// subscribe to them.
type WebhookDeliverer struct {
	Routes Routes
	Pools  Pools
	Key    *secrets.Key // nil when MB_SECRET_KEY is not set
	Sender WebhookSender
	IDs    domain.IDGenerator
	Now    func() time.Time
	Log    *slog.Logger
	// Jitter returns a value in [-1, 1) that spreads retries; nil means
	// random.
	Jitter func() float64
}

// Deliver sends every webhook that is due, once. A workspace that fails is
// logged, and the others are still delivered.
func (d *WebhookDeliverer) Deliver(ctx context.Context) error {
	routes, err := d.Routes.ListMigratableWorkspaces(ctx)
	if err != nil {
		return err
	}
	for _, r := range routes {
		db, err := d.Pools.Get(ctx, r.ID, r.DSNRef)
		if err == nil {
			err = d.DeliverWorkspace(ctx, r.ID, db)
		}
		if err != nil && ctx.Err() == nil {
			d.Log.Error("webhook delivery failed", "workspace", r.Slug, "error", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// Run delivers now and then once per interval, until ctx ends.
func (d *WebhookDeliverer) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := d.Deliver(ctx); err != nil && ctx.Err() == nil {
			d.Log.Error("webhook delivery failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// webhookResult is what became of one attempt.
type webhookResult int

const (
	webhookDelivered webhookResult = iota // accepted
	webhookDropped                        // won't be sent: the app may not see it, or has no subscription
	webhookGone                           // 410: disable the subscription
	webhookFailed                         // try again
)

// DeliverWorkspace sends the webhooks that are due in one workspace.
func (d *WebhookDeliverer) DeliverWorkspace(ctx context.Context, workspaceID string, db *store.DB) error {
	for {
		batch, err := db.ClaimWebhookDeliveries(ctx, d.Now(), webhookLease, webhookBatch)
		if err != nil {
			return err
		}
		for _, w := range batch {
			result, retryAfter, err := d.send(ctx, workspaceID, db, w)
			if err != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				d.Log.Warn("webhook not delivered", "event_seq", w.EventSeq, "app", w.AppID, "attempt", w.Attempts, "error", err)
			}
			if err := d.finish(ctx, db, w, result, retryAfter); err != nil {
				return err
			}
		}
		if len(batch) < webhookBatch {
			return nil
		}
	}
}

// send makes one attempt, after checking that the app may still see the
// event.
func (d *WebhookDeliverer) send(ctx context.Context, workspaceID string, db *store.DB, w store.WebhookDelivery) (webhookResult, time.Duration, error) {
	app, err := db.GetInstalledApp(ctx, w.AppID)
	if errors.Is(err, store.ErrNotFound) {
		return webhookDropped, 0, nil
	}
	if err != nil {
		return webhookFailed, 0, err
	}
	if app.Webhook == nil || !app.Webhook.Enabled {
		return webhookDropped, 0, nil
	}
	now := d.Now()
	viewer := store.Viewer{ActorID: app.ActorID, PrincipalID: app.ActorID, Role: "member", Scopes: app.GrantedScopes, Now: now}
	visible, err := db.EventVisible(ctx, viewer, w.EventSeq)
	if err != nil {
		return webhookFailed, 0, err
	}
	if !visible {
		return webhookDropped, 0, nil
	}
	e, err := db.GetEvent(ctx, w.EventSeq)
	if err != nil {
		return webhookFailed, 0, err
	}
	body, err := json.Marshal(wire.FromEvent(workspaceID, e))
	if err != nil {
		return webhookDropped, 0, err
	}
	secretList, err := d.secrets(workspaceID, app, now)
	if err != nil {
		return webhookFailed, 0, err
	}
	resp, err := d.Sender.Send(ctx, webhooks.Request{URL: app.Webhook.URL, ID: e.ID, Body: body, Secrets: secretList, At: now,
		Header: http.Header{
			"Meadowboard-Event-Type":       {e.Type},
			"Meadowboard-Event-Seq":        {strconv.FormatInt(e.Seq, 10)},
			"Meadowboard-Workspace-Id":     {workspaceID},
			"Meadowboard-Delivery-Attempt": {strconv.Itoa(w.Attempts)},
		}})
	switch {
	case err != nil:
		return webhookFailed, 0, err
	case resp.OK():
		return webhookDelivered, 0, nil
	case resp.Status == http.StatusGone:
		return webhookGone, 0, nil
	default:
		return webhookFailed, resp.RetryAfter, errors.New("answered " + strconv.Itoa(resp.Status))
	}
}

// secrets opens an app's signing secrets: the current one, and the
// previous one during its grace period.
func (d *WebhookDeliverer) secrets(workspaceID string, app store.AppRecord, now time.Time) ([]string, error) {
	if d.Key == nil || app.SigningSecretRef == nil {
		return nil, errors.New("no signing secret: MB_SECRET_KEY is not set")
	}
	purpose := webhooks.SecretPurpose(workspaceID, app.ActorID)
	current, err := d.Key.Open(*app.SigningSecretRef, purpose)
	if err != nil {
		return nil, err
	}
	out := []string{current}
	if app.PreviousSecretRef != nil && app.PreviousSecretExpiresAt != nil && now.Before(*app.PreviousSecretExpiresAt) {
		if prev, err := d.Key.Open(*app.PreviousSecretRef, purpose); err == nil {
			out = append(out, prev)
		}
	}
	return out, nil
}

// finish records the attempt: delivered, dropped or retried, and disables
// the subscription after 410 Gone or five days of failures.
func (d *WebhookDeliverer) finish(ctx context.Context, db *store.DB, w store.WebhookDelivery, result webhookResult, retryAfter time.Duration) error {
	now := d.Now()
	return db.InTx(ctx, func(tx *store.Tx) error {
		done, disable := true, ""
		switch result {
		case webhookDelivered:
			if _, err := tx.RecordWebhookAttempt(ctx, w.AppID, true, now); err != nil {
				return err
			}
		case webhookGone:
			disable = "gone"
		case webhookFailed:
			since, err := tx.RecordWebhookAttempt(ctx, w.AppID, false, now)
			if err != nil {
				return err
			}
			if since != nil && now.Sub(*since) >= webhookFailingLimit {
				disable = "failing"
			}
			done = w.Attempts >= webhookAttempts || disable != ""
		}
		jitter := d.Jitter
		if jitter == nil {
			jitter = randomJitter
		}
		retryAt := now.Add(max(webhookRetryDelay(w.Attempts, jitter()), min(retryAfter, maxRetryAfter)))
		if err := tx.FinishOutboxRow(ctx, w.EventSeq, w.Target, done, now, retryAt); err != nil {
			return err
		}
		if disable == "" {
			return nil
		}
		disabled, err := tx.DisableWebhook(ctx, w.AppID, disable, now)
		if err != nil || !disabled {
			return err
		}
		payload, err := json.Marshal(struct {
			Reason string `json:"reason"`
		}{disable})
		if err != nil {
			return err
		}
		_, err = tx.AppendEvent(ctx, store.NewEvent{ID: d.IDs.NewID().String(), Type: "app.webhook_disabled", SchemaVersion: 1,
			ActorID: w.AppID, OnBehalfOfID: w.AppID, Subject: store.Subject{Kind: "app", ID: w.AppID}, Payload: payload, OccurredAt: now})
		return err
	})
}
