package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/meadowboard/server/internal/domain"
)

// PushTargetPrefix starts the outbox target of a push to one device:
// "push:<subscription id>".
const PushTargetPrefix = "push:"

// PushTargets returns the outbox targets for pushing a notification with
// the given reason to the person at now: one per device, or none when their
// preferences don't push that reason, they have paused pushes, or now is in
// their quiet hours.
func (tx *Tx) PushTargets(ctx context.Context, actorID, reason string, now time.Time) ([]string, error) {
	prefs, _, err := notificationPreferences(ctx, tx.tx, actorID)
	if err != nil {
		return nil, err
	}
	if !prefs[reason] {
		return nil, nil
	}
	paused, err := pushPausedUntil(ctx, tx.tx, actorID, now)
	if err != nil {
		return nil, err
	}
	if paused != nil {
		return nil, nil
	}
	quiet, err := pushQuietHours(ctx, tx.tx, actorID)
	if err != nil {
		return nil, err
	}
	if quiet != nil {
		// A time zone that can no longer be loaded keeps no window.
		if loc, err := time.LoadLocation(quiet.TimeZone); err == nil &&
			(domain.QuietHours{Start: quiet.Start, End: quiet.End, TimeZone: loc}).Contains(now) {
			return nil, nil
		}
	}
	rows, err := tx.tx.Query(ctx, `SELECT id::text FROM push_subscriptions WHERE actor_id = $1 ORDER BY created_at, id`, actorID)
	if err != nil {
		return nil, fmt.Errorf("store: list push targets: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: list push targets: %w", err)
	}
	targets := make([]string, len(ids))
	for i, id := range ids {
		targets[i] = PushTargetPrefix + id
	}
	return targets, nil
}

// PushDelivery is a pending push of one notification to one device.
type PushDelivery struct {
	EventSeq    int64
	Target      string
	Attempts    int // including this one
	RecipientID string
	// Notification is the notification.created event's payload.
	Notification json.RawMessage
	// Subscription is nil when the device was removed or now belongs to
	// someone else.
	Subscription *PushSubscription
}

// ClaimPushDeliveries returns up to limit pushes that are due, and leases
// them until now+lease, so that another server instance doesn't send them
// too. A claimed push counts as an attempt.
func (db *DB) ClaimPushDeliveries(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]PushDelivery, error) {
	rows, err := db.pool.Query(ctx, `WITH due AS (
			SELECT event_seq, target FROM outbox
			WHERE delivered_at IS NULL AND target LIKE 'push:%' AND (next_attempt_at IS NULL OR next_attempt_at <= $1)
			ORDER BY next_attempt_at NULLS FIRST, event_seq
			LIMIT $3 FOR UPDATE SKIP LOCKED
		), claimed AS (
			UPDATE outbox o SET attempts = o.attempts + 1, next_attempt_at = $2
			FROM due WHERE o.event_seq = due.event_seq AND o.target = due.target
			RETURNING o.event_seq, o.target, o.attempts
		)
		SELECT c.event_seq, c.target, c.attempts, e.audience_actor_id::text, e.payload,
			s.id::text, s.actor_id::text, s.channel, s.endpoint, s.p256dh, s.auth_secret, s.device_label, s.created_at, s.last_used_at
		FROM claimed c
		JOIN events e ON e.seq = c.event_seq
		LEFT JOIN push_subscriptions s ON s.id::text = substr(c.target, 6) AND s.actor_id = e.audience_actor_id
		ORDER BY c.event_seq, c.target`, now, now.Add(lease), limit)
	if err != nil {
		return nil, fmt.Errorf("store: claim push deliveries: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (PushDelivery, error) {
		var d PushDelivery
		var recipient *string
		var s struct {
			ID, ActorID, Channel, Endpoint, P256DH, Auth *string
			DeviceLabel                                  *string
			CreatedAt, LastUsedAt                        *time.Time
		}
		if err := r.Scan(&d.EventSeq, &d.Target, &d.Attempts, &recipient, &d.Notification,
			&s.ID, &s.ActorID, &s.Channel, &s.Endpoint, &s.P256DH, &s.Auth, &s.DeviceLabel, &s.CreatedAt, &s.LastUsedAt); err != nil {
			return d, fmt.Errorf("store: claim push deliveries: %w", err)
		}
		if recipient != nil {
			d.RecipientID = *recipient
		}
		if s.ID != nil {
			d.Subscription = &PushSubscription{ID: *s.ID, ActorID: *s.ActorID, Channel: *s.Channel, Endpoint: *s.Endpoint,
				P256DH: *s.P256DH, Auth: *s.Auth, DeviceLabel: s.DeviceLabel, CreatedAt: *s.CreatedAt, LastUsedAt: s.LastUsedAt}
		}
		return d, nil
	})
}

// PushOutcome is what became of an attempt to push.
type PushOutcome int

const (
	// PushSent: the push service accepted it.
	PushSent PushOutcome = iota
	// PushDropped: it won't be sent, for example because the person may no
	// longer see it.
	PushDropped
	// PushGone: the push service no longer knows the device, which is
	// deleted.
	PushGone
	// PushRetry: try again at the given time.
	PushRetry
)

// FinishPushDelivery records the outcome of a claimed push. retryAt is
// only used with PushRetry.
func (db *DB) FinishPushDelivery(ctx context.Context, d PushDelivery, outcome PushOutcome, at, retryAt time.Time) error {
	return db.InTx(ctx, func(t *Tx) error {
		tx := t.tx
		var err error
		if outcome == PushRetry {
			_, err = tx.Exec(ctx, `UPDATE outbox SET next_attempt_at = $3 WHERE event_seq = $1 AND target = $2 AND delivered_at IS NULL`,
				d.EventSeq, d.Target, retryAt)
		} else {
			_, err = tx.Exec(ctx, `UPDATE outbox SET delivered_at = $3, next_attempt_at = NULL WHERE event_seq = $1 AND target = $2`,
				d.EventSeq, d.Target, at)
		}
		if err != nil {
			return fmt.Errorf("store: finish push delivery: %w", err)
		}
		id := strings.TrimPrefix(d.Target, PushTargetPrefix)
		switch outcome {
		case PushSent:
			_, err = tx.Exec(ctx, `UPDATE push_subscriptions SET last_used_at = $2 WHERE id::text = $1`, id, at)
		case PushGone:
			_, err = tx.Exec(ctx, `DELETE FROM push_subscriptions WHERE id::text = $1`, id)
		}
		if err != nil {
			return fmt.Errorf("store: finish push delivery: %w", err)
		}
		return nil
	})
}

// EventVisible reports whether the viewer may see the event with seq now.
func (db *DB) EventVisible(ctx context.Context, v Viewer, seq int64) (bool, error) {
	q := newVisibility(v, seq)
	var ok bool
	err := db.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events e WHERE e.seq = $1 AND `+q.eventVisible("e")+`)`, q.args...).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("store: event visibility: %w", err)
	}
	return ok, nil
}

// PushItem is what a push may say about an item.
type PushItem struct {
	ID    string
	Ref   string // project key and number, such as WEB-12
	Title string
	// ProjectKey is the key of the item's project, such as WEB.
	ProjectKey string
	// Restricted is true for a confidential item or one under embargo,
	// whose details never go into a push.
	Restricted bool
}

// GetPushItem returns an item for a push, or ErrNotFound.
func (db *DB) GetPushItem(ctx context.Context, id string, now time.Time) (PushItem, error) {
	var it PushItem
	err := db.pool.QueryRow(ctx, `SELECT i.id::text, p.key || '-' || i.number, i.title, i.confidential OR coalesce(i.embargo_until > $2, false), p.key
		FROM items i JOIN projects p ON p.id = i.project_id WHERE i.id = $1`, id, now).Scan(&it.ID, &it.Ref, &it.Title, &it.Restricted, &it.ProjectKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return PushItem{}, ErrNotFound
	}
	if err != nil {
		return PushItem{}, fmt.Errorf("store: read item for push: %w", err)
	}
	return it, nil
}
