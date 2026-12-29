package mutate

import (
	"context"
	"errors"
	"net/http"

	"github.com/meadowboard/server/internal/store"
)

// eraseItem implements specs/mutations/eraseItem.md.
func eraseItem(ctx context.Context, m *Mutation) error {
	var a struct {
		ItemID string `json:"item_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	return eraseContent(ctx, m, store.Erasure{Kind: "item", ID: a.ItemID}, "items")
}

// eraseComment implements specs/mutations/eraseComment.md.
func eraseComment(ctx context.Context, m *Mutation) error {
	var a struct {
		CommentID string `json:"comment_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	return eraseContent(ctx, m, store.Erasure{Kind: "comment", ID: a.CommentID}, "comments")
}

// eraseContent erases a deleted item or comment, whose rows were in table
// (specs/erasure.md).
func eraseContent(ctx context.Context, m *Mutation, e store.Erasure, table string) error {
	if err := requireSession(m); err != nil {
		return err
	}
	if !privileged(m) {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	if err := m.Tx.LockErasure(ctx); err != nil {
		return err
	}
	if exists, err := m.Tx.EntityIDTaken(ctx, table, e.ID); err != nil {
		return err
	} else if exists {
		return m.Reject(e.Kind + ".not_deleted")
	}
	d, err := m.Tx.GetDeletedContent(ctx, e.Kind, e.ID)
	if errors.Is(err, store.ErrNotFound) {
		return m.Reject(e.Kind + ".not_found")
	}
	if err != nil || d.Erased {
		return err
	}
	if err := m.Tx.EraseContent(ctx, e, m.Now); err != nil {
		return err
	}
	var payload any = struct{}{}
	if e.Kind == "comment" {
		payload = struct {
			ItemID string `json:"item_id"`
		}{d.ItemID}
	}
	if err := m.Emit(ctx, e.Kind+".erased", d.Subject, payload); err != nil {
		return err
	}
	return m.Tx.DiscardExportFiles(ctx, m.Now)
}
