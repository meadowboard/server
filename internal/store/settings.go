package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ConfigVersion returns the workspace's configuration version: how many
// configuration changes it has had (specs/config.md).
func (db *DB) ConfigVersion(ctx context.Context) (int64, error) {
	var v int64
	if err := db.pool.QueryRow(ctx, `SELECT config_version FROM workspace_settings`).Scan(&v); err != nil {
		return 0, fmt.Errorf("store: config version: %w", err)
	}
	return v, nil
}

// BumpConfigVersion counts one more configuration change, in the
// transaction that makes it, and returns the new version.
func (tx *Tx) BumpConfigVersion(ctx context.Context, at time.Time) (int64, error) {
	var v int64
	if err := tx.tx.QueryRow(ctx, `UPDATE workspace_settings SET config_version = config_version + 1, updated_at = $1
		RETURNING config_version`, at).Scan(&v); err != nil {
		return 0, fmt.Errorf("store: bump config version: %w", err)
	}
	return v, nil
}

// ConfigVersion is DB.ConfigVersion inside a transaction.
func (tx *Tx) ConfigVersion(ctx context.Context) (int64, error) {
	var v int64
	if err := tx.tx.QueryRow(ctx, `SELECT config_version FROM workspace_settings`).Scan(&v); err != nil {
		return 0, fmt.Errorf("store: config version: %w", err)
	}
	return v, nil
}

// LockConfigVersion returns the configuration version and locks it until
// the transaction ends, so no other configuration change commits in
// between.
func (tx *Tx) LockConfigVersion(ctx context.Context) (int64, error) {
	var v int64
	if err := tx.tx.QueryRow(ctx, `SELECT config_version FROM workspace_settings FOR UPDATE`).Scan(&v); err != nil {
		return 0, fmt.Errorf("store: lock config version: %w", err)
	}
	return v, nil
}

// Settings are the workspace-wide settings (specs/config.md, Settings).
type Settings struct {
	Name          *string // nil until the workspace is named
	DefaultLocale string
	Timezone      string
	WeekStartsOn  string // monday, sunday or saturday
	Version       int64
	UpdatedAt     time.Time
}

const settingsColumns = `name, default_locale, timezone, week_starts_on, version, updated_at`

func scanSettings(row pgx.Row) (Settings, error) {
	var s Settings
	err := row.Scan(&s.Name, &s.DefaultLocale, &s.Timezone, &s.WeekStartsOn, &s.Version, &s.UpdatedAt)
	return s, err
}

// Settings returns the workspace's settings.
func (db *DB) Settings(ctx context.Context) (Settings, error) {
	s, err := scanSettings(db.pool.QueryRow(ctx, `SELECT `+settingsColumns+` FROM workspace_settings`))
	if err != nil {
		return Settings{}, fmt.Errorf("store: settings: %w", err)
	}
	return s, nil
}

// LockSettings returns the workspace's settings and locks them until the
// transaction ends.
func (tx *Tx) LockSettings(ctx context.Context) (Settings, error) {
	s, err := scanSettings(tx.tx.QueryRow(ctx, `SELECT `+settingsColumns+` FROM workspace_settings FOR UPDATE`))
	if err != nil {
		return Settings{}, fmt.Errorf("store: lock settings: %w", err)
	}
	return s, nil
}

// UpdateSettings stores the workspace's settings and returns their new
// version.
func (tx *Tx) UpdateSettings(ctx context.Context, s Settings, at time.Time) (int64, error) {
	var v int64
	err := tx.tx.QueryRow(ctx, `UPDATE workspace_settings SET name = $1, default_locale = $2, timezone = $3, week_starts_on = $4,
			version = version + 1, updated_at = $5 RETURNING version`, s.Name, s.DefaultLocale, s.Timezone, s.WeekStartsOn, at).Scan(&v)
	if err != nil {
		return 0, fmt.Errorf("store: update settings: %w", err)
	}
	return v, nil
}
