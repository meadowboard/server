package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// SetItemWatch records an explicit choice by a person to watch an item or
// not (specs/notifications.md, Watching). It reports whether anything
// changed: setting the same explicit choice again changes nothing.
func (tx *Tx) SetItemWatch(ctx context.Context, itemID, actorID string, watching bool, at time.Time) (bool, error) {
	var was, explicit bool
	err := tx.tx.QueryRow(ctx, `SELECT watching, explicit FROM item_watches WHERE item_id = $1 AND actor_id = $2 FOR UPDATE`,
		itemID, actorID).Scan(&was, &explicit)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return false, fmt.Errorf("store: read item watch: %w", err)
	case explicit && was == watching:
		return false, nil
	}
	_, err = tx.tx.Exec(ctx, `INSERT INTO item_watches (item_id, actor_id, watching, explicit, created_at, updated_at)
		VALUES ($1, $2, $3, true, $4, $4)
		ON CONFLICT (item_id, actor_id) DO UPDATE SET watching = excluded.watching, explicit = true, updated_at = excluded.updated_at`,
		itemID, actorID, watching, at)
	if err != nil {
		return false, fmt.Errorf("store: set item watch: %w", err)
	}
	return true, nil
}

// WatchItemAutomatically makes the given humans watch an item, unless they
// chose explicitly. Actors that are not humans are ignored.
func (tx *Tx) WatchItemAutomatically(ctx context.Context, itemID string, actorIDs []string, at time.Time) error {
	if len(actorIDs) == 0 {
		return nil
	}
	_, err := tx.tx.Exec(ctx, `INSERT INTO item_watches (item_id, actor_id, watching, explicit, created_at, updated_at)
		SELECT $1, a.id, true, false, $3, $3 FROM actors a WHERE a.id = ANY($2::uuid[]) AND a.kind = 'human'
		ON CONFLICT (item_id, actor_id) DO NOTHING`, itemID, actorIDs, at)
	if err != nil {
		return fmt.Errorf("store: watch item: %w", err)
	}
	return nil
}

// IsWatching reports whether the actor watches the item.
func (db *DB) IsWatching(ctx context.Context, itemID, actorID string) (bool, error) {
	var watching bool
	err := db.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM item_watches WHERE item_id = $1 AND actor_id = $2 AND watching)`,
		itemID, actorID).Scan(&watching)
	if err != nil {
		return false, fmt.Errorf("store: read item watch: %w", err)
	}
	return watching, nil
}

// CanSeeItem reports whether the viewer may see the item, inside the
// transaction.
func (tx *Tx) CanSeeItem(ctx context.Context, v Viewer, itemID string) (bool, error) {
	q := newVisibility(v, itemID)
	var ok bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM items i JOIN projects p ON p.id = i.project_id
		WHERE i.id = $1 AND `+q.item("i", "p")+`)`, q.args...).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("store: item visibility: %w", err)
	}
	return ok, nil
}

// CommentItemID returns the item a comment belongs to, or ErrNotFound.
func (tx *Tx) CommentItemID(ctx context.Context, commentID string) (string, error) {
	var id string
	err := tx.tx.QueryRow(ctx, `SELECT item_id::text FROM comments WHERE id = $1`, commentID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("store: read comment item: %w", err)
	}
	return id, nil
}

// ThreadParticipants returns the authors of a top-level comment and of
// its replies, oldest first.
func (tx *Tx) ThreadParticipants(ctx context.Context, parentCommentID string) ([]string, error) {
	rows, err := tx.tx.Query(ctx, `SELECT author_actor_id::text FROM comments WHERE id = $1 OR parent_comment_id = $1
		GROUP BY author_actor_id ORDER BY min(created_at), author_actor_id`, parentCommentID)
	if err != nil {
		return nil, fmt.Errorf("store: read thread participants: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: read thread participants: %w", err)
	}
	return ids, nil
}
