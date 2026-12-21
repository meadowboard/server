package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ReviewFull reports whether a review status of the project holds at least
// its limit of items that are not archived (specs/dispatch.md).
func (db *DB) ReviewFull(ctx context.Context, projectID string) (bool, error) {
	var full bool
	err := db.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM statuses s
		WHERE s.project_id = $1 AND s.category = 'review' AND s.wip_limit IS NOT NULL
		AND (SELECT count(*) FROM items i WHERE i.status_id = s.id AND i.archived_at IS NULL) >= s.wip_limit)`, projectID).Scan(&full)
	if err != nil {
		return false, fmt.Errorf("store: review full: %w", err)
	}
	return full, nil
}

// NextItemCandidates returns up to limit ids of items the viewer can see
// that actor may take next, best first (specs/dispatch.md): ready (a
// status of the todo category), not archived, unassigned or assigned to
// actor, without another actor's claim that holds at now, and with one of
// labelIDs when there are any. They are in rank order.
func (db *DB) NextItemCandidates(ctx context.Context, v Viewer, projectID, actorID string, labelIDs []string, now time.Time, limit int) ([]string, error) {
	q := newVisibility(v, projectID, actorID, now, limit)
	where := []string{`i.project_id = $1`, `i.archived_at IS NULL`, q.item("i", "p"),
		`EXISTS (SELECT 1 FROM statuses s WHERE s.id = i.status_id AND s.category = 'todo')`,
		`(i.assignee_actor_id IS NULL OR i.assignee_actor_id = $2::uuid)`,
		`(i.claimed_by_actor_id IS NULL OR i.claimed_by_actor_id = $2::uuid OR i.claim_expires_at <= $3)`}
	if len(labelIDs) > 0 {
		where = append(where, "EXISTS (SELECT 1 FROM item_labels il WHERE il.item_id = i.id AND il.label_id = ANY("+q.arg(labelIDs)+"::uuid[]))")
	}
	rows, err := db.pool.Query(ctx, `SELECT i.id::text FROM items i JOIN projects p ON p.id = i.project_id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY i.rank, i.number LIMIT $4`, q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: next item candidates: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: next item candidates: %w", err)
	}
	return ids, nil
}
