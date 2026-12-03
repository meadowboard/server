package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// InstalledApp is an installed app and its current manifest.
type InstalledApp struct {
	ActorID  string
	AppKey   string
	Manifest json.RawMessage
}

// GetAppByKey returns the installed app with a manifest id, or
// ErrNotFound.
func (db *DB) GetAppByKey(ctx context.Context, appKey string) (InstalledApp, error) {
	return getApp(ctx, db.pool, `app_key = $1`, appKey)
}

// GetApp returns the installed app of an actor, or ErrNotFound.
func (db *DB) GetApp(ctx context.Context, actorID string) (InstalledApp, error) {
	return getApp(ctx, db.pool, `actor_id = $1`, actorID)
}

func getApp(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, where string, arg string) (InstalledApp, error) {
	var a InstalledApp
	err := q.QueryRow(ctx, `SELECT actor_id::text, app_key, manifest FROM apps WHERE `+where, arg).Scan(&a.ActorID, &a.AppKey, &a.Manifest)
	if errors.Is(err, pgx.ErrNoRows) {
		return InstalledApp{}, ErrNotFound
	}
	if err != nil {
		return InstalledApp{}, fmt.Errorf("store: get app: %w", err)
	}
	return a, nil
}

// InsertApp records an installed app.
func (tx *Tx) InsertApp(ctx context.Context, a InstalledApp, installedBy string, scopes []string, at time.Time) error {
	if scopes == nil {
		scopes = []string{}
	}
	_, err := tx.tx.Exec(ctx, `INSERT INTO apps (actor_id, app_key, manifest, manifest_version, installed_by, granted_scopes, created_at, updated_at)
		VALUES ($1, $2, $3, 1, $4, $5, $6, $6)`, a.ActorID, a.AppKey, []byte(a.Manifest), installedBy, scopes, at)
	if err != nil {
		return fmt.Errorf("store: insert app: %w", err)
	}
	return nil
}

// CustomFieldNamespaceUsed reports whether any item has a value in a
// namespace, as left behind by an uninstalled app.
func (tx *Tx) CustomFieldNamespaceUsed(ctx context.Context, namespace string) (bool, error) {
	var used bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM custom_field_values WHERE namespace = $1)`, namespace).Scan(&used)
	if err != nil {
		return false, fmt.Errorf("store: custom field namespace: %w", err)
	}
	return used, nil
}

// SetCustomFieldValue stores a value, or clears it when value is nil.
func (tx *Tx) SetCustomFieldValue(ctx context.Context, itemID, namespace, key string, value json.RawMessage, at time.Time) error {
	var err error
	if value == nil {
		_, err = tx.tx.Exec(ctx, `DELETE FROM custom_field_values WHERE item_id = $1 AND namespace = $2 AND key = $3`, itemID, namespace, key)
	} else {
		_, err = tx.tx.Exec(ctx, `INSERT INTO custom_field_values (item_id, namespace, key, value, updated_at) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (item_id, namespace, key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			itemID, namespace, key, []byte(value), at)
	}
	if err != nil {
		return fmt.Errorf("store: set custom field value: %w", err)
	}
	return nil
}

// CustomFieldChangedSince reports whether someone other than by changed
// the custom field namespace/key after version base.
func (tx *Tx) CustomFieldChangedSince(ctx context.Context, itemID string, base int64, namespace, key string, by Author) (bool, error) {
	var changed bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events
		WHERE subject_kind = 'item' AND subject_id = $1 AND type = 'item.updated'
		AND (payload->>'version')::bigint > $2 AND payload->'changes'->'custom_fields'->$3 ? $4`+notByAuthor(5, 6)+`)`,
		itemID, base, namespace, key, by.ActorID, by.OnBehalfOfID).Scan(&changed)
	if err != nil {
		return false, fmt.Errorf("store: custom field changed: %w", err)
	}
	return changed, nil
}

// UninstallApp removes an app's installation. Its custom field values
// stay, read-only.
func (tx *Tx) UninstallApp(ctx context.Context, actorID string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM apps WHERE actor_id = $1`, actorID); err != nil {
		return fmt.Errorf("store: uninstall app: %w", err)
	}
	return nil
}
