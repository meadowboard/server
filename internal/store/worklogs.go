package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Worklog is time an actor spent on an item on one day.
type Worklog struct {
	ID           string
	ItemID       string
	ProjectID    string // the item's project, filled in by reads
	ActorID      string
	OnBehalfOfID string
	SpentByID    string // whose time it is: ActorID or OnBehalfOfID
	Minutes      int
	SpentOn      time.Time
	Note         string
	CreatedAt    time.Time
}

const worklogColumns = `w.id::text, w.item_id::text, i.project_id::text, w.actor_id::text, w.on_behalf_of_actor_id::text, w.spent_by_actor_id::text,
	w.minutes, w.spent_on, w.note, w.created_at`

func scanWorklog(row pgx.Row) (Worklog, error) {
	var w Worklog
	err := row.Scan(&w.ID, &w.ItemID, &w.ProjectID, &w.ActorID, &w.OnBehalfOfID, &w.SpentByID, &w.Minutes, &w.SpentOn, &w.Note, &w.CreatedAt)
	return w, err
}

// InsertWorklog stores a new worklog.
func (tx *Tx) InsertWorklog(ctx context.Context, w Worklog) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO worklogs (id, item_id, actor_id, on_behalf_of_actor_id, spent_by_actor_id, minutes, spent_on, note, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, w.ID, w.ItemID, w.ActorID, w.OnBehalfOfID, w.SpentByID, w.Minutes, w.SpentOn, w.Note, w.CreatedAt)
	if err != nil {
		return fmt.Errorf("store: insert worklog: %w", err)
	}
	return nil
}

// LockWorklog returns a worklog on an item the viewer can see and locks it
// until the transaction ends, or ErrNotFound.
func (tx *Tx) LockWorklog(ctx context.Context, v Viewer, id string) (Worklog, error) {
	q := newVisibility(v, id)
	w, err := scanWorklog(tx.tx.QueryRow(ctx, `SELECT `+worklogColumns+` FROM worklogs w JOIN items i ON i.id = w.item_id
		JOIN projects p ON p.id = i.project_id WHERE w.id = $1 AND `+q.item("i", "p")+` FOR UPDATE OF w`, q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Worklog{}, ErrNotFound
	}
	if err != nil {
		return Worklog{}, fmt.Errorf("store: lock worklog: %w", err)
	}
	return w, nil
}

// DeleteWorklog deletes a worklog.
func (tx *Tx) DeleteWorklog(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM worklogs WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: delete worklog: %w", err)
	}
	return nil
}

// WorklogCursor is the position after which a page of worklogs starts.
type WorklogCursor struct {
	SpentOn   time.Time
	CreatedAt time.Time
	ID        string
}

// ListWorklogs returns the worklogs of an item the viewer can see, the
// latest day first, and the minutes logged on the item in total. It
// returns ErrNotFound when the item is not visible.
func (db *DB) ListWorklogs(ctx context.Context, v Viewer, itemID string, after *WorklogCursor, limit int) ([]Worklog, int64, error) {
	q := newVisibility(v, itemID)
	var visible bool
	var total int64
	if err := db.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM items i JOIN projects p ON p.id = i.project_id WHERE i.id = $1 AND `+q.item("i", "p")+`),
		(SELECT coalesce(sum(minutes), 0) FROM worklogs WHERE item_id = $1)`, q.args...).Scan(&visible, &total); err != nil {
		return nil, 0, fmt.Errorf("store: list worklogs: %w", err)
	}
	if !visible {
		return nil, 0, ErrNotFound
	}
	q = newVisibility(v, itemID)
	where := "w.item_id = $1"
	if after != nil {
		where += " AND (w.spent_on, w.created_at, w.id) < (" + q.arg(after.SpentOn) + "::date, " + q.arg(after.CreatedAt) + ", " + q.arg(after.ID) + "::uuid)"
	}
	rows, err := db.pool.Query(ctx, `SELECT `+worklogColumns+` FROM worklogs w JOIN items i ON i.id = w.item_id WHERE `+where+`
		ORDER BY w.spent_on DESC, w.created_at DESC, w.id DESC LIMIT `+q.arg(limit), q.args...)
	if err != nil {
		return nil, 0, fmt.Errorf("store: list worklogs: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Worklog, error) { return scanWorklog(r) })
	if err != nil {
		return nil, 0, fmt.Errorf("store: list worklogs: %w", err)
	}
	return out, total, nil
}
