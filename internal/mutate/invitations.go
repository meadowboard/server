package mutate

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/store"
)

func invitationSubject(id string) store.Subject { return store.Subject{Kind: "invitation", ID: id} }

// requireMemberAdmin lets only owners and admins signed in with a session
// through.
func requireMemberAdmin(m *Mutation) error {
	if err := requireSession(m); err != nil {
		return err
	}
	if !privileged(m) {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	if m.exec.Members == nil {
		return errNoMemberDirectory
	}
	return nil
}

// inviteMember implements specs/mutations/inviteMember.md.
func inviteMember(ctx context.Context, m *Mutation) error {
	var a struct {
		InvitationID string `json:"invitation_id"`
		Email        string `json:"email"`
		Role         string `json:"role"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if err := requireMemberAdmin(m); err != nil {
		return err
	}
	if a.Role == "owner" && m.Caller.Viewer.Role != "owner" {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	if err := m.Tx.LockMemberChanges(ctx); err != nil {
		return err
	}
	member, err := m.exec.Members.IsMemberEmail(ctx, m.exec.WorkspaceID, a.Email)
	if err != nil {
		return err
	}
	if member {
		return Reject(http.StatusUnprocessableEntity, "member.already_member")
	}
	pending, err := m.Tx.HasPendingInvitation(ctx, a.Email, m.Now)
	if err != nil {
		return err
	}
	if pending {
		return Reject(http.StatusUnprocessableEntity, "invitation.already_pending")
	}
	inv := store.Invitation{ID: a.InvitationID, Email: a.Email, Role: a.Role, InvitedByID: m.Caller.Actor.ID,
		CreatedAt: m.Now, ExpiresAt: m.Now.Add(store.InvitationValidity)}
	if err := m.Tx.InsertInvitation(ctx, inv); err != nil {
		return err
	}
	var outbox []string
	if m.exec.InvitationEmails {
		outbox = append(outbox, store.InvitationEmailTarget)
	}
	return m.emitTo(ctx, "invitation.created", invitationSubject(inv.ID), struct {
		Email     string    `json:"email"`
		Role      string    `json:"role"`
		ExpiresAt time.Time `json:"expires_at"`
	}{inv.Email, inv.Role, inv.ExpiresAt.UTC()}, store.VisibilityAdmins, "", outbox...)
}

// revokeInvitation implements specs/mutations/revokeInvitation.md.
func revokeInvitation(ctx context.Context, m *Mutation) error {
	var a struct {
		InvitationID string `json:"invitation_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if err := requireMemberAdmin(m); err != nil {
		return err
	}
	inv, err := m.Tx.LockInvitation(ctx, a.InvitationID)
	if errors.Is(err, store.ErrNotFound) {
		return NotFound("invitation")
	}
	if err != nil {
		return err
	}
	switch {
	case inv.AcceptedAt != nil:
		return Reject(http.StatusUnprocessableEntity, "invitation.already_accepted")
	case inv.RevokedAt != nil || !inv.ExpiresAt.After(m.Now):
		return nil
	case inv.Role == "owner" && m.Caller.Viewer.Role != "owner":
		return Reject(http.StatusForbidden, "permission.denied")
	}
	if err := m.Tx.RevokeInvitation(ctx, inv.ID, m.Now); err != nil {
		return err
	}
	return m.EmitToAdmins(ctx, "invitation.revoked", invitationSubject(inv.ID), struct{}{})
}
