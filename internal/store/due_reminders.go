package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Due-date reminder kinds (specs/notifications.md, Due dates).
const (
	DueSoon = "due_soon"
	Overdue = "overdue"
)

// DueItem is an open item that is due for a reminder.
type DueItem struct {
	ItemID          string
	ProjectID       string
	AssigneeActorID *string
	CreatedBy       string
}

// ItemsDueForReminder returns up to limit open items whose due day is
// dueOn and that have no reminder of kind for that day yet. An item is
// open while its status is neither done nor cancelled and neither it nor
// its project is archived.
func (db *DB) ItemsDueForReminder(ctx context.Context, kind string, dueOn time.Time, limit int) ([]DueItem, error) {
	rows, err := db.pool.Query(ctx, `SELECT i.id::text, i.project_id::text, i.assignee_actor_id::text, i.created_by::text
		FROM items i
		JOIN statuses s ON s.id = i.status_id
		JOIN projects p ON p.id = i.project_id
		WHERE i.due_on = $1 AND i.archived_at IS NULL AND p.archived_at IS NULL
			AND s.category NOT IN ('done', 'cancelled')
			AND NOT EXISTS (SELECT 1 FROM item_due_reminders r WHERE r.item_id = i.id AND r.kind = $2 AND r.due_on = $1)
		ORDER BY i.id
		LIMIT $3`, dueOn, kind, limit)
	if err != nil {
		return nil, fmt.Errorf("store: items due for reminder: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (DueItem, error) {
		var d DueItem
		err := row.Scan(&d.ItemID, &d.ProjectID, &d.AssigneeActorID, &d.CreatedBy)
		return d, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: items due for reminder: %w", err)
	}
	return out, nil
}

// LockDueItem locks an item that is due for a reminder of kind on dueOn
// and reports whether it still is: open, still due that day, and not yet
// reminded.
func (tx *Tx) LockDueItem(ctx context.Context, itemID, kind string, dueOn time.Time) (DueItem, bool, error) {
	var d DueItem
	err := tx.tx.QueryRow(ctx, `SELECT i.id::text, i.project_id::text, i.assignee_actor_id::text, i.created_by::text
		FROM items i
		JOIN statuses s ON s.id = i.status_id
		JOIN projects p ON p.id = i.project_id
		WHERE i.id = $1 AND i.due_on = $2 AND i.archived_at IS NULL AND p.archived_at IS NULL
			AND s.category NOT IN ('done', 'cancelled')
			AND NOT EXISTS (SELECT 1 FROM item_due_reminders r WHERE r.item_id = i.id AND r.kind = $3 AND r.due_on = $2)
		FOR UPDATE OF i`, itemID, dueOn, kind).Scan(&d.ItemID, &d.ProjectID, &d.AssigneeActorID, &d.CreatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return DueItem{}, false, nil
	}
	if err != nil {
		return DueItem{}, false, fmt.Errorf("store: lock due item: %w", err)
	}
	return d, true, nil
}

// DueOnSetter returns who last set an item's due day, and on whose
// behalf, from its events. ok is false when no event set it, for example
// for an imported item.
func (tx *Tx) DueOnSetter(ctx context.Context, itemID string) (actorID, onBehalfOfID string, ok bool, err error) {
	err = tx.tx.QueryRow(ctx, `SELECT actor_id::text, on_behalf_of_actor_id::text FROM events
		WHERE subject_kind = 'item' AND subject_id = $1
			AND ((type = 'item.created' AND payload->'item'->>'due_on' IS NOT NULL)
				OR (type = 'item.updated' AND payload->'changes' ? 'due_on'))
		ORDER BY seq DESC LIMIT 1`, itemID).Scan(&actorID, &onBehalfOfID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, fmt.Errorf("store: due day setter: %w", err)
	}
	return actorID, onBehalfOfID, true, nil
}

// InsertDueReminder records that the reminder of kind for an item's due
// day was written by the event at seq.
func (tx *Tx) InsertDueReminder(ctx context.Context, itemID, kind string, dueOn time.Time, seq int64, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `INSERT INTO item_due_reminders (item_id, kind, due_on, event_seq, created_at)
		VALUES ($1, $2, $3, $4, $5)`, itemID, kind, dueOn, seq, at); err != nil {
		return fmt.Errorf("store: insert due reminder: %w", err)
	}
	return nil
}

// ItemAssignee returns an item's assignee, or "" when it has none.
func (tx *Tx) ItemAssignee(ctx context.Context, itemID string) (string, error) {
	var assignee *string
	err := tx.tx.QueryRow(ctx, `SELECT assignee_actor_id::text FROM items WHERE id = $1`, itemID).Scan(&assignee)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("store: item assignee: %w", err)
	}
	if assignee == nil {
		return "", nil
	}
	return *assignee, nil
}
