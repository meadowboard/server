package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Comment is a comment on an item.
type Comment struct {
	ID           string
	ItemID       string
	ParentID     *string // the comment this one replies to
	ProjectID    string  // the item's project, for event subjects
	AuthorID     string
	OnBehalfOfID string
	BodyMD       string
	EditedAt     *time.Time
	CreatedAt    time.Time
	Version      int64
	Reactions    []Reaction
	ResolvedAt   *time.Time // when the thread was resolved; top-level comments only
	ResolvedBy   *string    // who resolved it
}

// Reaction is one emoji on a comment with the actors who reacted with
// it, earliest first.
type Reaction struct {
	Emoji    string   `json:"emoji"`
	ActorIDs []string `json:"actor_ids"`
}

// commentColumns reads a comment with its reactions, grouped by emoji in
// the order each emoji was first used.
const commentColumns = `c.id::text, c.item_id::text, i.project_id::text, c.author_actor_id::text, c.on_behalf_of_actor_id::text,
	c.body_md, c.edited_at, c.created_at, c.version, c.parent_comment_id::text, c.resolved_at, c.resolved_by_actor_id::text,
	COALESCE((SELECT jsonb_agg(jsonb_build_object('emoji', g.emoji, 'actor_ids', g.actor_ids) ORDER BY g.first_at, g.emoji)
		FROM (SELECT r.emoji, min(r.created_at) AS first_at, jsonb_agg(r.actor_id::text ORDER BY r.created_at, r.actor_id) AS actor_ids
			FROM comment_reactions r WHERE r.comment_id = c.id GROUP BY r.emoji) g), '[]'::jsonb)`

func scanComment(row pgx.Row) (Comment, error) {
	var c Comment
	var reactions []byte
	if err := row.Scan(&c.ID, &c.ItemID, &c.ProjectID, &c.AuthorID, &c.OnBehalfOfID, &c.BodyMD, &c.EditedAt, &c.CreatedAt, &c.Version, &c.ParentID, &c.ResolvedAt, &c.ResolvedBy, &reactions); err != nil {
		return c, err
	}
	if err := json.Unmarshal(reactions, &c.Reactions); err != nil {
		return c, fmt.Errorf("store: comment reactions: %w", err)
	}
	return c, nil
}

// MaxReactionEmojis is how many different emoji a comment can carry.
const MaxReactionEmojis = 20

// AddReaction adds the actor's reaction to a comment and reports whether
// it was new.
func (tx *Tx) AddReaction(ctx context.Context, commentID, actorID, emoji string, at time.Time) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `INSERT INTO comment_reactions (comment_id, actor_id, emoji, created_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT DO NOTHING`, commentID, actorID, emoji, at)
	if err != nil {
		return false, fmt.Errorf("store: add reaction: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// RemoveReaction removes the actor's reaction from a comment and reports
// whether there was one.
func (tx *Tx) RemoveReaction(ctx context.Context, commentID, actorID, emoji string) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `DELETE FROM comment_reactions WHERE comment_id = $1 AND actor_id = $2 AND emoji = $3`, commentID, actorID, emoji)
	if err != nil {
		return false, fmt.Errorf("store: remove reaction: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// InsertComment stores a new comment.
func (tx *Tx) InsertComment(ctx context.Context, c Comment) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO comments (id, item_id, parent_comment_id, author_actor_id, on_behalf_of_actor_id, body_md, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`, c.ID, c.ItemID, c.ParentID, c.AuthorID, c.OnBehalfOfID, c.BodyMD, c.CreatedAt)
	if err != nil {
		return fmt.Errorf("store: insert comment: %w", err)
	}
	return nil
}

// LockComment returns a comment on an item the viewer can see and locks
// it until the transaction ends, or ErrNotFound.
func (tx *Tx) LockComment(ctx context.Context, v Viewer, id string) (Comment, error) {
	q := newVisibility(v, id)
	c, err := scanComment(tx.tx.QueryRow(ctx, `SELECT `+commentColumns+` FROM comments c JOIN items i ON i.id = c.item_id
		JOIN projects p ON p.id = i.project_id WHERE c.id = $1 AND `+q.item("i", "p")+` FOR UPDATE OF c`, q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Comment{}, ErrNotFound
	}
	if err != nil {
		return Comment{}, fmt.Errorf("store: lock comment: %w", err)
	}
	return c, nil
}

// EditComment replaces a comment's body.
func (tx *Tx) EditComment(ctx context.Context, id, body string, at time.Time) error {
	_, err := tx.tx.Exec(ctx, `UPDATE comments SET body_md = $2, edited_at = $3, updated_at = $3, version = version + 1 WHERE id = $1`, id, body, at)
	if err != nil {
		return fmt.Errorf("store: edit comment: %w", err)
	}
	return nil
}

// ResolveComment marks a thread resolved, or open again when by is
// empty, and bumps the comment's version.
func (tx *Tx) ResolveComment(ctx context.Context, id, by string, at time.Time) error {
	var resolvedAt *time.Time
	if by != "" {
		resolvedAt = &at
	}
	_, err := tx.tx.Exec(ctx, `UPDATE comments SET resolved_at = $2, resolved_by_actor_id = $3, updated_at = $4, version = version + 1 WHERE id = $1`,
		id, resolvedAt, nullIfEmpty(by), at)
	if err != nil {
		return fmt.Errorf("store: resolve comment: %w", err)
	}
	return nil
}

// CommentReplies returns the replies to a comment, oldest first. Every
// reply is on the same item, so whoever sees the comment sees them.
func (tx *Tx) CommentReplies(ctx context.Context, id string) ([]Comment, error) {
	replies, err := collect(ctx, tx.tx, scanComment, `SELECT `+commentColumns+` FROM comments c JOIN items i ON i.id = c.item_id
		WHERE c.parent_comment_id = $1 ORDER BY c.created_at, c.id`, id)
	if err != nil {
		return nil, fmt.Errorf("store: comment replies: %w", err)
	}
	return replies, nil
}

// DeleteComment deletes a comment and its replies.
func (tx *Tx) DeleteComment(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM comments WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: delete comment: %w", err)
	}
	return nil
}

// CommentCursor is the position after which a comment page starts.
type CommentCursor struct {
	CreatedAt time.Time
	ID        string
}

// ListComments returns the comments of an item the viewer can see, oldest
// first. It returns ErrNotFound when the item is not visible.
func (db *DB) ListComments(ctx context.Context, v Viewer, itemID string, after *CommentCursor, limit int) ([]Comment, error) {
	if _, err := db.GetItem(ctx, v, itemID); err != nil {
		return nil, err
	}
	q := newVisibility(v, itemID)
	where := "c.item_id = $1 AND " + q.item("i", "p")
	if after != nil {
		where += " AND (c.created_at, c.id) > (" + q.arg(after.CreatedAt) + ", " + q.arg(after.ID) + "::uuid)"
	}
	rows, err := db.pool.Query(ctx, `SELECT `+commentColumns+` FROM comments c JOIN items i ON i.id = c.item_id
		JOIN projects p ON p.id = i.project_id WHERE `+where+` ORDER BY c.created_at, c.id LIMIT `+q.arg(limit), q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list comments: %w", err)
	}
	comments, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Comment, error) { return scanComment(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list comments: %w", err)
	}
	return comments, nil
}

// AddItemLink adds a link and reports whether it did not exist yet.
func (tx *Tx) AddItemLink(ctx context.Context, l ItemLink, at time.Time) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `INSERT INTO item_links (from_item_id, to_item_id, kind, created_at) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
		l.FromItemID, l.ToItemID, l.Kind, at)
	if err != nil {
		return false, fmt.Errorf("store: add item link: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// RemoveItemLink removes a link and reports whether it existed.
func (tx *Tx) RemoveItemLink(ctx context.Context, l ItemLink) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `DELETE FROM item_links WHERE from_item_id = $1 AND to_item_id = $2 AND kind = $3`, l.FromItemID, l.ToItemID, l.Kind)
	if err != nil {
		return false, fmt.Errorf("store: remove item link: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// AttachmentRef is where an attachment belongs.
type AttachmentRef struct {
	ID        string
	ItemID    string
	ProjectID string
}

// LockAttachment returns an attachment on an item the viewer can see and
// locks it until the transaction ends, or ErrNotFound.
func (tx *Tx) LockAttachment(ctx context.Context, v Viewer, id string) (AttachmentRef, error) {
	q := newVisibility(v, id)
	var a AttachmentRef
	err := tx.tx.QueryRow(ctx, `SELECT a.id::text, a.item_id::text, i.project_id::text FROM attachments a JOIN items i ON i.id = a.item_id
		JOIN projects p ON p.id = i.project_id WHERE a.id = $1 AND `+q.item("i", "p")+` FOR UPDATE OF a`, q.args...).Scan(&a.ID, &a.ItemID, &a.ProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return AttachmentRef{}, ErrNotFound
	}
	if err != nil {
		return AttachmentRef{}, fmt.Errorf("store: lock attachment: %w", err)
	}
	return a, nil
}

// DeleteAttachment deletes an attachment link.
func (tx *Tx) DeleteAttachment(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM attachments WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: delete attachment: %w", err)
	}
	return nil
}
