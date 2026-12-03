package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// PushSubscription is a device registered for push notifications.
type PushSubscription struct {
	ID          string
	ActorID     string
	Channel     string // web_push
	Endpoint    string
	P256DH      string
	Auth        string
	DeviceLabel *string
	CreatedAt   time.Time
	LastUsedAt  *time.Time
}

const pushColumns = `id::text, actor_id::text, channel, endpoint, p256dh, auth_secret, device_label, created_at, last_used_at`

func scanPush(r pgx.CollectableRow) (PushSubscription, error) {
	var s PushSubscription
	return s, r.Scan(&s.ID, &s.ActorID, &s.Channel, &s.Endpoint, &s.P256DH, &s.Auth, &s.DeviceLabel, &s.CreatedAt, &s.LastUsedAt)
}

// SavePushSubscription registers a device. An endpoint that is already
// registered keeps its id and gets the new keys, label and owner.
func (db *DB) SavePushSubscription(ctx context.Context, s PushSubscription, at time.Time) (PushSubscription, error) {
	rows, err := db.pool.Query(ctx, `INSERT INTO push_subscriptions (id, actor_id, channel, endpoint, p256dh, auth_secret, device_label, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)
		ON CONFLICT (endpoint) DO UPDATE SET actor_id = excluded.actor_id, channel = excluded.channel, p256dh = excluded.p256dh,
			auth_secret = excluded.auth_secret, device_label = excluded.device_label, updated_at = excluded.updated_at
		RETURNING `+pushColumns, s.ID, s.ActorID, s.Channel, s.Endpoint, s.P256DH, s.Auth, s.DeviceLabel, at)
	if err != nil {
		return PushSubscription{}, fmt.Errorf("store: save push subscription: %w", err)
	}
	saved, err := pgx.CollectExactlyOneRow(rows, scanPush)
	if err != nil {
		return PushSubscription{}, fmt.Errorf("store: save push subscription: %w", err)
	}
	return saved, nil
}

// ListPushSubscriptions returns the actor's devices, oldest first.
func (db *DB) ListPushSubscriptions(ctx context.Context, actorID string) ([]PushSubscription, error) {
	rows, err := db.pool.Query(ctx, `SELECT `+pushColumns+` FROM push_subscriptions WHERE actor_id = $1 ORDER BY created_at, id`, actorID)
	if err != nil {
		return nil, fmt.Errorf("store: list push subscriptions: %w", err)
	}
	subs, err := pgx.CollectRows(rows, scanPush)
	if err != nil {
		return nil, fmt.Errorf("store: list push subscriptions: %w", err)
	}
	return subs, nil
}

// DeletePushSubscription removes one of the actor's devices, or returns
// ErrNotFound.
func (db *DB) DeletePushSubscription(ctx context.Context, actorID, id string) error {
	tag, err := db.pool.Exec(ctx, `DELETE FROM push_subscriptions WHERE id = $1 AND actor_id = $2`, id, actorID)
	if err != nil {
		return fmt.Errorf("store: delete push subscription: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
