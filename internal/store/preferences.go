package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// PreferenceKeys are the preferences a person can set (specs/preferences.md).
var PreferenceKeys = []string{"theme", "contrast", "density", "motion", "sidebar", "language", "week_start", "time_format"}

// PreferenceDefault returns the value of a preference that was never set:
// system for every key but sidebar, which starts at start.
func PreferenceDefault(key string) string {
	if key == "sidebar" {
		return "start"
	}
	return "system"
}

// Preferences maps every preference key to its value.
type Preferences map[string]string

func defaultPreferences() Preferences {
	p := Preferences{}
	for _, k := range PreferenceKeys {
		p[k] = PreferenceDefault(k)
	}
	return p
}

type queryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func readPreferences(ctx context.Context, q queryer, actorID string, lock bool) (Preferences, error) {
	sql := `SELECT key, value FROM preferences WHERE actor_id = $1`
	if lock {
		sql += ` FOR UPDATE`
	}
	rows, err := q.Query(ctx, sql, nullUUID(actorID))
	if err != nil {
		return nil, fmt.Errorf("store: read preferences: %w", err)
	}
	p := defaultPreferences()
	var k, v string
	if _, err := pgx.ForEachRow(rows, []any{&k, &v}, func() error {
		p[k] = v
		return nil
	}); err != nil {
		return nil, fmt.Errorf("store: read preferences: %w", err)
	}
	return p, nil
}

// GetPreferences returns a person's preferences, with the default for
// every key never set. An actor with none gets the defaults.
func (db *DB) GetPreferences(ctx context.Context, actorID string) (Preferences, error) {
	return readPreferences(ctx, db.pool, actorID, false)
}

// SetPreferences changes the given keys of a person's preferences (the
// default value resets a key) and returns every key after the change and
// whether anything changed.
func (tx *Tx) SetPreferences(ctx context.Context, actorID string, changes Preferences, at time.Time) (Preferences, bool, error) {
	current, err := readPreferences(ctx, tx.tx, actorID, true)
	if err != nil {
		return nil, false, err
	}
	changed := false
	for k, v := range changes {
		if current[k] == v {
			continue
		}
		changed = true
		current[k] = v
		if v == PreferenceDefault(k) {
			_, err = tx.tx.Exec(ctx, `DELETE FROM preferences WHERE actor_id = $1 AND key = $2`, actorID, k)
		} else {
			_, err = tx.tx.Exec(ctx, `INSERT INTO preferences (actor_id, key, value, updated_at) VALUES ($1, $2, $3, $4)
				ON CONFLICT (actor_id, key) DO UPDATE SET value = EXCLUDED.value, updated_at = EXCLUDED.updated_at`, actorID, k, v, at)
		}
		if err != nil {
			return nil, false, fmt.Errorf("store: set preferences: %w", err)
		}
	}
	return current, changed, nil
}
