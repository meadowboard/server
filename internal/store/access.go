package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// HasExplicitAccess reports whether the viewer has explicit access to an
// item: it may read confidential items and is an owner or admin, the
// item's creator or assignee, or on its access list.
func (tx *Tx) HasExplicitAccess(ctx context.Context, v Viewer, itemID string) (bool, error) {
	if !v.ConfidentialRead() {
		return false, nil
	}
	q := newVisibility(v, itemID)
	var ok bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM items i WHERE i.id = $1 AND `+q.explicit("i")+`)`, q.args...).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("store: explicit access: %w", err)
	}
	return ok, nil
}

// SetConfidentiality changes whether an item is confidential and its
// embargo, and returns the new version.
func (tx *Tx) SetConfidentiality(ctx context.Context, id string, confidential bool, embargoUntil *time.Time, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE items SET confidential = $2, embargo_until = $3, updated_at = $4, version = version + 1
		WHERE id = $1 RETURNING version`, id, confidential, embargoUntil, at).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("store: set confidentiality: %w", err)
	}
	return version, nil
}

// GrantItemAccess adds an actor to an item's access list and reports
// whether it was not on it yet.
func (tx *Tx) GrantItemAccess(ctx context.Context, itemID, actorID, grantedBy string, at time.Time) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `INSERT INTO item_access (item_id, actor_id, granted_by, created_at) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
		itemID, actorID, grantedBy, at)
	if err != nil {
		return false, fmt.Errorf("store: grant item access: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// RevokeItemAccess removes an actor from an item's access list and
// reports whether it was on it.
func (tx *Tx) RevokeItemAccess(ctx context.Context, itemID, actorID string) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `DELETE FROM item_access WHERE item_id = $1 AND actor_id = $2`, itemID, actorID)
	if err != nil {
		return false, fmt.Errorf("store: revoke item access: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ItemAccessList returns the actors on an item's access list, in id
// order.
func (tx *Tx) ItemAccessList(ctx context.Context, itemID string) ([]string, error) {
	rows, err := tx.tx.Query(ctx, `SELECT actor_id::text FROM item_access WHERE item_id = $1 ORDER BY actor_id`, itemID)
	if err != nil {
		return nil, fmt.Errorf("store: read item access: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: read item access: %w", err)
	}
	return ids, nil
}
