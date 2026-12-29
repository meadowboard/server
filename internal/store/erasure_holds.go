package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErasureHold keeps the content of a project from being erased
// (specs/erasure.md, Holds).
type ErasureHold struct {
	ProjectID string
	HeldBy    string
	HeldAt    time.Time
}

// SetErasureHold sets or releases a project's hold and reports whether
// that changed anything. The caller holds LockErasure.
func (tx *Tx) SetErasureHold(ctx context.Context, projectID string, held bool, by string, at time.Time) (bool, error) {
	query, args := `DELETE FROM erasure_holds WHERE project_id = $1`, []any{projectID}
	if held {
		query, args = `INSERT INTO erasure_holds (project_id, held_by, held_at) VALUES ($1, $2, $3) ON CONFLICT (project_id) DO NOTHING`, []any{projectID, by, at}
	}
	tag, err := tx.tx.Exec(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("store: set erasure hold: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// ErasureHeld reports whether a project that deleted content was ever in is
// on hold. A comment was wherever its item was.
func (tx *Tx) ErasureHeld(ctx context.Context, d DeletedContent) (bool, error) {
	var held bool
	err := tx.tx.QueryRow(ctx, `SELECT `+heldContent("$1::text", "$2::uuid", "$3::uuid"),
		d.Subject.Kind, d.Subject.ID, nullIfEmpty(d.ItemID)).Scan(&held)
	if err != nil {
		return false, fmt.Errorf("store: erasure held: %w", err)
	}
	return held, nil
}

// heldContent returns a predicate that is true when an item or comment was
// ever in a project that is on hold. itemID is the item of a comment.
func heldContent(kind, id, itemID string) string {
	return `EXISTS (SELECT 1 FROM erasure_holds h JOIN events x ON x.subject_project_id = h.project_id
		WHERE (x.subject_kind = ` + kind + ` AND x.subject_id = ` + id + `) OR (x.subject_kind = 'item' AND x.subject_id = ` + itemID + `))`
}

// ListErasureHolds returns the workspace's holds, oldest first.
func (db *DB) ListErasureHolds(ctx context.Context) ([]ErasureHold, error) {
	rows, err := db.pool.Query(ctx, `SELECT project_id::text, held_by::text, held_at FROM erasure_holds ORDER BY held_at, project_id`)
	if err != nil {
		return nil, fmt.Errorf("store: list erasure holds: %w", err)
	}
	holds, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ErasureHold, error) {
		var h ErasureHold
		return h, r.Scan(&h.ProjectID, &h.HeldBy, &h.HeldAt)
	})
	if err != nil {
		return nil, fmt.Errorf("store: list erasure holds: %w", err)
	}
	return holds, nil
}
