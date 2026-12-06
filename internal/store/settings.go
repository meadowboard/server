package store

import (
	"context"
	"fmt"
	"time"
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
