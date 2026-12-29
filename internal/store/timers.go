package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// WorkTimer is the timer a person has running on an item.
type WorkTimer struct {
	ActorID   string
	ItemID    string
	StartedAt time.Time
	// Visible is whether the viewer that read the timer can see the item.
	Visible bool
}

func workTimerQuery(v Viewer, person string) (string, []any) {
	q := newVisibility(v, person)
	return `SELECT t.item_id::text, t.started_at, (` + q.item("i", "p") + `) IS TRUE FROM work_timers t JOIN items i ON i.id = t.item_id
		JOIN projects p ON p.id = i.project_id WHERE t.actor_id = $1`, q.args
}

func scanWorkTimer(row pgx.Row, person string) (WorkTimer, error) {
	t := WorkTimer{ActorID: person}
	err := row.Scan(&t.ItemID, &t.StartedAt, &t.Visible)
	if errors.Is(err, pgx.ErrNoRows) {
		return WorkTimer{}, ErrNotFound
	}
	if err != nil {
		return WorkTimer{}, fmt.Errorf("store: work timer: %w", err)
	}
	return t, nil
}

// GetWorkTimer returns a person's timer, or ErrNotFound.
func (db *DB) GetWorkTimer(ctx context.Context, v Viewer, person string) (WorkTimer, error) {
	sql, args := workTimerQuery(v, person)
	return scanWorkTimer(db.pool.QueryRow(ctx, sql, args...), person)
}

// LockWorkTimer returns a person's timer and locks it until the
// transaction ends, or ErrNotFound.
func (tx *Tx) LockWorkTimer(ctx context.Context, v Viewer, person string) (WorkTimer, error) {
	sql, args := workTimerQuery(v, person)
	return scanWorkTimer(tx.tx.QueryRow(ctx, sql+` FOR UPDATE OF t`, args...), person)
}

// InsertWorkTimer starts a person's timer. It reports false when they
// already have one.
func (tx *Tx) InsertWorkTimer(ctx context.Context, t WorkTimer) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `INSERT INTO work_timers (actor_id, item_id, started_at) VALUES ($1, $2, $3)
		ON CONFLICT (actor_id) DO NOTHING`, t.ActorID, t.ItemID, t.StartedAt)
	if err != nil {
		return false, fmt.Errorf("store: insert work timer: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// DeleteWorkTimer removes a person's timer on an item and reports whether
// there was one.
func (tx *Tx) DeleteWorkTimer(ctx context.Context, actorID, itemID string) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `DELETE FROM work_timers WHERE actor_id = $1 AND item_id = $2`, actorID, itemID)
	if err != nil {
		return false, fmt.Errorf("store: delete work timer: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
