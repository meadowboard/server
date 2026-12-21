package store

import (
	"context"
	"fmt"
	"time"
)

// Criterion is an acceptance criterion of an item.
type Criterion struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Met  bool   `json:"met"`
}

// criteriaColumn is an item's acceptance criteria as one JSON array, in
// the order they were added.
const criteriaColumn = `(SELECT coalesce(jsonb_agg(jsonb_build_object('id', c.id::text, 'text', c.text, 'met', c.met) ORDER BY c.position), '[]'::jsonb)
	FROM item_criteria c WHERE c.item_id = i.id)`

// AddCriterion appends a criterion to an item's list.
func (tx *Tx) AddCriterion(ctx context.Context, itemID string, c Criterion, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `INSERT INTO item_criteria (id, item_id, position, text, met, created_at, updated_at)
		VALUES ($1, $2, (SELECT coalesce(max(position), 0) + 1 FROM item_criteria WHERE item_id = $2), $3, $4, $5, $5)`,
		c.ID, itemID, c.Text, c.Met, at); err != nil {
		return fmt.Errorf("store: add criterion: %w", err)
	}
	return nil
}

// UpdateCriterion stores a criterion's new text and met flag.
func (tx *Tx) UpdateCriterion(ctx context.Context, itemID string, c Criterion, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE item_criteria SET text = $3, met = $4, updated_at = $5 WHERE item_id = $1 AND id = $2`,
		itemID, c.ID, c.Text, c.Met, at); err != nil {
		return fmt.Errorf("store: update criterion: %w", err)
	}
	return nil
}

// RemoveCriterion deletes a criterion from an item.
func (tx *Tx) RemoveCriterion(ctx context.Context, itemID, id string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM item_criteria WHERE item_id = $1 AND id = $2`, itemID, id); err != nil {
		return fmt.Errorf("store: remove criterion: %w", err)
	}
	return nil
}

// CriterionChangedSince reports whether someone other than by changed the
// criterion after version base.
func (tx *Tx) CriterionChangedSince(ctx context.Context, itemID string, base int64, id string, by Author) (bool, error) {
	var changed bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events
		WHERE subject_kind = 'item' AND subject_id = $1 AND type = 'item.updated'
		AND (payload->>'version')::bigint > $2 AND payload->'changes'->'criteria' ? $3`+notByAuthor(4, 5)+`)`,
		itemID, base, id, by.ActorID, by.OnBehalfOfID).Scan(&changed)
	if err != nil {
		return false, fmt.Errorf("store: criterion changed: %w", err)
	}
	return changed, nil
}
