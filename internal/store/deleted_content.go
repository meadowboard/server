package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// DeletedEntry is a deleted item or comment in the list owners and admins
// choose from when they erase (specs/erasure.md).
type DeletedEntry struct {
	Seq       int64 // of the event that deleted it
	Kind      string
	ID        string
	ProjectID string
	ItemID    *string // the item of a comment
	Reference string
	Title     *string // nil for a comment and once erased
	AuthorID  string
	DeletedAt time.Time
	DeletedBy string
	ErasedAt  *time.Time
	ErasedBy  *string
	Held      bool
}

// DeletedFilter narrows ListDeletedContent. Empty fields match everything.
type DeletedFilter struct {
	ProjectID string
	AuthorID  string
	Erased    *bool
}

// ListDeletedContent returns deleted items, and comments whose item still
// exists, latest deletion first. before is the seq to continue from, or 0.
func (db *DB) ListDeletedContent(ctx context.Context, f DeletedFilter, before int64, limit int) ([]DeletedEntry, error) {
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	// i is the row of a comment's item, and c the event that created the
	// item or comment.
	where := []string{"d.type IN ('item.deleted', 'comment.deleted')", "(d.subject_kind = 'item') = (i.id IS NULL)"}
	if before > 0 {
		where = append(where, "d.seq < "+arg(before))
	}
	if f.ProjectID != "" {
		where = append(where, "d.subject_project_id = "+arg(f.ProjectID))
	}
	if f.AuthorID != "" {
		where = append(where, "c.actor_id = "+arg(f.AuthorID))
	}
	if f.Erased != nil {
		where = append(where, "(er.occurred_at IS NOT NULL) = "+arg(*f.Erased))
	}
	// lastChange is an item's last value of a field: from its latest
	// change, or as it was created.
	lastChange := func(field string) string {
		return `coalesce((SELECT x.payload->'changes'->'` + field + `'->>'to' FROM events x WHERE x.subject_kind = 'item' AND x.subject_id = d.subject_id
			AND x.type = 'item.updated' AND x.payload->'changes' ? '` + field + `' ORDER BY x.seq DESC LIMIT 1), c.payload->'item'->>'` + field + `')`
	}
	rows, err := db.pool.Query(ctx, `SELECT d.seq, d.subject_kind, d.subject_id::text, d.subject_project_id::text, d.payload->>'item_id',
			p.key || '-' || coalesce(i.number::text, `+lastChange("number")+`),
			CASE WHEN d.subject_kind = 'item' AND er.occurred_at IS NULL THEN `+lastChange("title")+` END,
			c.actor_id::text, d.occurred_at, d.actor_id::text, er.occurred_at, er.actor_id::text,
			`+heldContent("d.subject_kind", "d.subject_id", "(d.payload->>'item_id')::uuid")+`
		FROM events d
		JOIN LATERAL (SELECT x.actor_id, x.payload FROM events x WHERE x.subject_kind = d.subject_kind AND x.subject_id = d.subject_id
			AND x.type IN ('item.created', 'comment.created') ORDER BY x.seq DESC LIMIT 1) c ON true
		LEFT JOIN LATERAL (SELECT x.occurred_at, x.actor_id FROM events x WHERE x.subject_kind = d.subject_kind AND x.subject_id = d.subject_id
			AND x.type IN `+erasureEvents+` ORDER BY x.seq DESC LIMIT 1) er ON true
		LEFT JOIN items i ON i.id = coalesce((d.payload->>'item_id')::uuid, d.subject_id)
		JOIN projects p ON p.id = coalesce(i.project_id, d.subject_project_id)
		WHERE `+strings.Join(where, " AND ")+` ORDER BY d.seq DESC LIMIT `+arg(limit), args...)
	if err != nil {
		return nil, fmt.Errorf("store: list deleted content: %w", err)
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (DeletedEntry, error) {
		var e DeletedEntry
		return e, r.Scan(&e.Seq, &e.Kind, &e.ID, &e.ProjectID, &e.ItemID, &e.Reference, &e.Title, &e.AuthorID, &e.DeletedAt, &e.DeletedBy, &e.ErasedAt, &e.ErasedBy, &e.Held)
	})
	if err != nil {
		return nil, fmt.Errorf("store: list deleted content: %w", err)
	}
	return list, nil
}
