package mutate

import (
	"context"
	"errors"
	"net/http"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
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

// eraseDocument implements specs/mutations/eraseDocument.md.
func eraseDocument(ctx context.Context, m *Mutation) error {
	var a struct {
		DocumentID string `json:"document_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	return eraseContent(ctx, m, store.Erasure{Kind: "document", ID: a.DocumentID}, "documents")
}

// eraseProjectUpdate implements specs/mutations/eraseProjectUpdate.md.
func eraseProjectUpdate(ctx context.Context, m *Mutation) error {
	var a struct {
		UpdateID string `json:"update_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	return eraseContent(ctx, m, store.Erasure{Kind: "project_update", ID: a.UpdateID}, "project_updates")
}

// eraseContent erases deleted content, whose rows were in table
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
	if held, err := m.Tx.ErasureHeld(ctx, d); err != nil {
		return err
	} else if held {
		return m.Reject("erasure.held")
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

// setErasureHold implements specs/mutations/setErasureHold.md.
func setErasureHold(ctx context.Context, m *Mutation) error {
	var a struct {
		ProjectID string `json:"project_id"`
		Held      bool   `json:"held"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if err := requireSession(m); err != nil {
		return err
	}
	if m.Caller.Viewer.Role != "owner" {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	// The lock keeps the hold and an erasure from passing each other.
	if err := m.Tx.LockErasure(ctx); err != nil {
		return err
	}
	if exists, err := m.Tx.EntityIDTaken(ctx, "projects", a.ProjectID); err != nil {
		return err
	} else if !exists {
		return m.Reject("project.not_found")
	}
	changed, err := m.Tx.SetErasureHold(ctx, a.ProjectID, a.Held, m.Caller.Actor.ID, m.Now)
	if err != nil || !changed {
		return err
	}
	return m.EmitToAdmins(ctx, "project.erasure_hold_changed", projectSubject(a.ProjectID), struct {
		Held bool `json:"held"`
	}{a.Held})
}

// erasePerson implements specs/mutations/erasePerson.md.
func erasePerson(ctx context.Context, m *Mutation) error {
	var a struct {
		ActorID string `json:"actor_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if err := requireSession(m); err != nil {
		return err
	}
	if !privileged(m) {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	person, role, err := memberChangeStart(ctx, m, a.ActorID)
	if err != nil {
		return err
	}
	if person.Erased {
		return nil
	}
	if role != "" || person.Status == "active" {
		return m.Reject("member.still_member")
	}
	if err := m.Tx.LockErasure(ctx); err != nil {
		return err
	}
	if held, err := m.Tx.PersonHeld(ctx, person.ID); err != nil {
		return err
	} else if held {
		return m.Reject("erasure.held")
	}
	var email string
	if person.AccountID != "" {
		acc, err := m.exec.Members.GetAccount(ctx, person.AccountID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		email = acc.Email
	}
	person.DisplayName, person.Erased = "msg:actor.erased_name", true
	if m.exec.Message != nil {
		settings, err := m.DB.Settings(ctx)
		if err != nil {
			return err
		}
		person.DisplayName = m.exec.Message(settings.DefaultLocale, "actor.erased_name")
	}
	if err := m.Tx.ErasePerson(ctx, person.ID, email, person.DisplayName, m.Now); err != nil {
		return err
	}
	if err := m.emitMemberChange(ctx, "actor.erased", person.ID, struct {
		Actor wire.Actor `json:"actor"`
	}{wire.FromActor(person)}); err != nil {
		return err
	}
	return m.Tx.DiscardExportFiles(ctx, m.Now)
}
