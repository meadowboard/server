package mutate

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type linkArgs struct {
	FromItemID string `json:"from_item_id"`
	ToItemID   string `json:"to_item_id"`
	Kind       string `json:"kind"`
}

type linkPayload struct {
	ToItemID string `json:"to_item_id"`
	Kind     string `json:"kind"`
	Version  int64  `json:"version"`
}

// linkItems implements specs/mutations/linkItems.md.
func linkItems(ctx context.Context, m *Mutation) error {
	return changeLink(ctx, m, true)
}

// unlinkItems implements specs/mutations/unlinkItems.md.
func unlinkItems(ctx context.Context, m *Mutation) error {
	return changeLink(ctx, m, false)
}

func changeLink(ctx context.Context, m *Mutation, add bool) error {
	var a linkArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if add && a.FromItemID == a.ToItemID {
		return m.Reject("link.self")
	}
	from, err := lockItem(ctx, m, a.FromItemID)
	if err != nil {
		return err
	}
	if _, err := m.DB.GetItem(ctx, m.Caller.Viewer, a.ToItemID); errors.Is(err, store.ErrNotFound) {
		return NotFound("item")
	} else if err != nil {
		return err
	}
	link := store.ItemLink{FromItemID: from.ID, ToItemID: a.ToItemID, Kind: a.Kind}
	var changed bool
	event := "item.link_added"
	if add {
		changed, err = m.Tx.AddItemLink(ctx, link, m.Now)
	} else {
		changed, err = m.Tx.RemoveItemLink(ctx, link)
		event = "item.link_removed"
	}
	if err != nil || !changed {
		return err
	}
	version, err := m.Tx.UpdateItem(ctx, from.ID, store.ItemChanges{}, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, event, itemSubject(from), linkPayload{ToItemID: a.ToItemID, Kind: a.Kind, Version: version})
}

func commentSubject(c store.Comment) store.Subject {
	return store.Subject{Kind: "comment", ID: c.ID, ProjectID: c.ProjectID}
}

// commentBody normalizes a comment body and checks its length.
func commentBody(body string) (string, error) {
	body = domain.NormalizeMarkdown(body)
	if !domain.TextLengthBetween(body, 1, 65536) {
		return "", InvalidArg("/body_md")
	}
	return body, nil
}

type addCommentArgs struct {
	CommentID       string  `json:"comment_id"`
	ItemID          string  `json:"item_id"`
	ParentCommentID *string `json:"parent_comment_id"`
	BodyMD          string  `json:"body_md"`
}

// addComment implements specs/mutations/addComment.md.
func addComment(ctx context.Context, m *Mutation) error {
	var a addCommentArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	body, err := commentBody(a.BodyMD)
	if err != nil {
		return err
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "comments", a.CommentID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/comment_id"}
	}
	if a.ParentCommentID != nil {
		// A reply answers a top-level comment on the same item.
		parent, err := m.Tx.LockComment(ctx, m.Caller.Viewer, *a.ParentCommentID)
		if errors.Is(err, store.ErrNotFound) {
			return m.Reject("comment.not_found")
		}
		if err != nil {
			return err
		}
		if parent.ItemID != it.ID || parent.ParentID != nil {
			return m.Reject("comment.parent_invalid")
		}
	}
	principal := m.Caller.Viewer.PrincipalID
	if principal == "" {
		principal = m.Caller.Actor.ID
	}
	c := store.Comment{
		ID: a.CommentID, ItemID: it.ID, ParentID: a.ParentCommentID, ProjectID: it.ProjectID, AuthorID: m.Caller.Actor.ID, OnBehalfOfID: principal,
		BodyMD: body, CreatedAt: m.Now, Version: 1,
	}
	if err := m.Tx.InsertComment(ctx, c); err != nil {
		return err
	}
	return m.Emit(ctx, "comment.created", commentSubject(c), struct {
		Comment wire.Comment `json:"comment"`
	}{wire.FromComment(c)})
}

// lockComment locks a comment the caller can see, on an item of a project
// that is not archived.
func lockComment(ctx context.Context, m *Mutation, id string) (store.Comment, error) {
	c, err := m.Tx.LockComment(ctx, m.Caller.Viewer, id)
	if errors.Is(err, store.ErrNotFound) {
		return c, m.Reject("comment.not_found")
	}
	if err != nil {
		return c, err
	}
	if _, err := lockOpenProject(ctx, m, c.ProjectID); err != nil {
		return c, err
	}
	return c, nil
}

type editCommentArgs struct {
	CommentID string `json:"comment_id"`
	BodyMD    string `json:"body_md"`
}

type commentEditedPayload struct {
	Changes  map[string]fieldChange `json:"changes"`
	EditedAt time.Time              `json:"edited_at"`
}

// editComment implements specs/mutations/editComment.md.
func editComment(ctx context.Context, m *Mutation) error {
	var a editCommentArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	body, err := commentBody(a.BodyMD)
	if err != nil {
		return err
	}
	c, err := lockComment(ctx, m, a.CommentID)
	if err != nil {
		return err
	}
	if c.AuthorID != m.Caller.Actor.ID {
		return m.Reject("comment.not_author")
	}
	if body == c.BodyMD {
		return nil
	}
	if err := m.Tx.EditComment(ctx, c.ID, body, m.Now); err != nil {
		return err
	}
	return m.Emit(ctx, "comment.edited", commentSubject(c), commentEditedPayload{
		Changes: map[string]fieldChange{"body_md": {From: c.BodyMD, To: body}}, EditedAt: m.Now,
	})
}

type deleteCommentArgs struct {
	CommentID string `json:"comment_id"`
}

// deleteComment implements specs/mutations/deleteComment.md.
func deleteComment(ctx context.Context, m *Mutation) error {
	var a deleteCommentArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	c, err := lockComment(ctx, m, a.CommentID)
	var r *Rejection
	if errors.As(err, &r) && r.ReasonKey == "comment.not_found" {
		// Deleting again, or after the item was deleted, is applied
		// without an event.
		if deleted, err := m.Tx.WasDeleted(ctx, "comment", a.CommentID); err != nil || deleted {
			return err
		}
		if gone, err := m.Tx.ItemOfChildDeleted(ctx, "comment", a.CommentID); err != nil || gone {
			return err
		}
	}
	if err != nil {
		return err
	}
	role := m.Caller.Viewer.Role
	if c.AuthorID != m.Caller.Actor.ID && role != "owner" && role != "admin" {
		return m.Reject("comment.not_allowed")
	}
	// The replies go with the comment, each with its own event first, so
	// clients drop them like any deleted comment.
	replies, err := m.Tx.CommentReplies(ctx, c.ID)
	if err != nil {
		return err
	}
	if err := m.Tx.DeleteComment(ctx, c.ID); err != nil {
		return err
	}
	for _, r := range append(replies, c) {
		if err := m.Emit(ctx, "comment.deleted", commentSubject(r), struct {
			ItemID string `json:"item_id"`
		}{r.ItemID}); err != nil {
			return err
		}
	}
	return nil
}

type reactionArgs struct {
	CommentID string `json:"comment_id"`
	Emoji     string `json:"emoji"`
}

type reactionPayload struct {
	ItemID  string `json:"item_id"`
	Emoji   string `json:"emoji"`
	ActorID string `json:"actor_id"`
}

// addReaction implements specs/mutations/addReaction.md.
func addReaction(ctx context.Context, m *Mutation) error { return changeReaction(ctx, m, true) }

// removeReaction implements specs/mutations/removeReaction.md.
func removeReaction(ctx context.Context, m *Mutation) error { return changeReaction(ctx, m, false) }

func changeReaction(ctx context.Context, m *Mutation, add bool) error {
	var a reactionArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if !domain.IsReactionEmoji(a.Emoji) {
		return InvalidArg("/emoji")
	}
	c, err := lockComment(ctx, m, a.CommentID)
	if err != nil {
		return err
	}
	actor := m.Caller.Actor.ID
	var changed bool
	event := "comment.reaction_added"
	if add {
		if !slices.ContainsFunc(c.Reactions, func(r store.Reaction) bool { return r.Emoji == a.Emoji }) && len(c.Reactions) >= store.MaxReactionEmojis {
			return m.Reject("comment.reaction_limit_reached")
		}
		changed, err = m.Tx.AddReaction(ctx, c.ID, actor, a.Emoji, m.Now)
	} else {
		event = "comment.reaction_removed"
		changed, err = m.Tx.RemoveReaction(ctx, c.ID, actor, a.Emoji)
	}
	if err != nil || !changed {
		return err
	}
	return m.Emit(ctx, event, commentSubject(c), reactionPayload{ItemID: c.ItemID, Emoji: a.Emoji, ActorID: actor})
}

type resolveCommentArgs struct {
	CommentID string `json:"comment_id"`
}

type commentResolvedPayload struct {
	ItemID            string    `json:"item_id"`
	ResolvedAt        time.Time `json:"resolved_at"`
	ResolvedByActorID string    `json:"resolved_by_actor_id"`
}

type commentUnresolvedPayload struct {
	ItemID string `json:"item_id"`
}

// resolveComment implements specs/mutations/resolveComment.md.
func resolveComment(ctx context.Context, m *Mutation) error { return changeResolution(ctx, m, true) }

// unresolveComment implements specs/mutations/unresolveComment.md.
func unresolveComment(ctx context.Context, m *Mutation) error { return changeResolution(ctx, m, false) }

func changeResolution(ctx context.Context, m *Mutation, resolve bool) error {
	var a resolveCommentArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	c, err := lockComment(ctx, m, a.CommentID)
	if err != nil {
		return err
	}
	if c.ParentID != nil {
		return m.Reject("comment.not_top_level")
	}
	if resolve == (c.ResolvedAt != nil) {
		return nil
	}
	if !resolve {
		if err := m.Tx.ResolveComment(ctx, c.ID, "", m.Now); err != nil {
			return err
		}
		return m.Emit(ctx, "comment.unresolved", commentSubject(c), commentUnresolvedPayload{ItemID: c.ItemID})
	}
	actor := m.Caller.Actor.ID
	if err := m.Tx.ResolveComment(ctx, c.ID, actor, m.Now); err != nil {
		return err
	}
	return m.Emit(ctx, "comment.resolved", commentSubject(c), commentResolvedPayload{ItemID: c.ItemID, ResolvedAt: m.Now, ResolvedByActorID: actor})
}
