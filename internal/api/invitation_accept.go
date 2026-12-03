package api

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/events"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// acceptInvitation signs in a person who has a pending invitation to the
// workspace and is not a member yet (specs/members.md, Invitations). It
// returns errUnauthenticated when there is no pending invitation.
func (a *API) acceptInvitation(ctx context.Context, ws Workspace, email, acceptLanguage string) (Principal, error) {
	now := a.opts.Clock.Now()
	inv, err := ws.DB.PendingInvitationByEmail(ctx, email, now)
	if errors.Is(err, store.ErrNotFound) {
		return Principal{}, errUnauthenticated
	}
	if err != nil {
		return Principal{}, err
	}
	name, _, _ := strings.Cut(inv.Email, "@")
	acc, err := a.opts.Accounts.EnsureAccount(ctx, store.NewAccount{ID: a.opts.IDs.NewID().String(), Email: inv.Email,
		DisplayName: name, Locale: a.opts.EmailText.Locale(acceptLanguage), TimeZone: "UTC", CreatedAt: now})
	if err != nil {
		return Principal{}, err
	}
	accepted := false
	err = ws.DB.InTx(ctx, func(tx *store.Tx) error {
		if err := tx.LockMemberChanges(ctx); err != nil {
			return err
		}
		inv, err := tx.LockInvitation(ctx, inv.ID)
		if err != nil {
			return err
		}
		if inv.AcceptedAt != nil || inv.RevokedAt != nil || !inv.ExpiresAt.After(now) {
			return nil // accepted, revoked or expired meanwhile
		}
		accepted = true
		return a.recordAcceptance(ctx, tx, inv, acc, now)
	})
	if err != nil {
		return Principal{}, err
	}
	if !accepted {
		return Principal{}, errUnauthenticated
	}
	a.streams.notify(ws.ID)
	// The membership applies to this sign-in (specs/members.md, Where the
	// data lives). If this fails, the outbox applies it later.
	if err := events.ApplyMemberChanges(ctx, ws.DB, a.opts.Directory, ws.ID, a.opts.Clock.Now()); err != nil {
		return Principal{}, err
	}
	return a.sessionPrincipal(ctx, ws, acc.ID)
}

// recordAcceptance creates or enables the person's human actor, adds the
// membership and marks the invitation accepted, with their events. The
// events have the new member as their actor and the inviter as
// on_behalf_of.
func (a *API) recordAcceptance(ctx context.Context, tx *store.Tx, inv store.Invitation, acc store.Account, now time.Time) error {
	actor, err := tx.HumanActorByAccount(ctx, acc.ID)
	created := errors.Is(err, store.ErrNotFound)
	if err != nil && !created {
		return err
	}
	if created {
		name := acc.DisplayName
		if name == "" {
			name, _, _ = strings.Cut(acc.Email, "@")
		}
		actor = store.Actor{ID: a.opts.IDs.NewID().String(), Kind: "human", AccountID: acc.ID, DisplayName: name, Status: "active"}
		if err := tx.InsertActor(ctx, actor, now); err != nil {
			return err
		}
	} else if actor.Status != "active" {
		if err := tx.SetActorStatus(ctx, actor.ID, "active", now); err != nil {
			return err
		}
	}
	if err := tx.MarkInvitationAccepted(ctx, inv.ID, actor.ID, now); err != nil {
		return err
	}
	appendEvent := func(eventType string, subject store.Subject, payload any, visibility string, outbox ...string) error {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		_, err = tx.AppendEvent(ctx, store.NewEvent{ID: a.opts.IDs.NewID().String(), Type: eventType, SchemaVersion: 1,
			ActorID: actor.ID, OnBehalfOfID: inv.InvitedByID, Subject: subject, Payload: raw,
			Visibility: visibility, OccurredAt: now, Outbox: outbox})
		return err
	}
	actorSubject := store.Subject{Kind: "actor", ID: actor.ID}
	switch {
	case created:
		err = appendEvent("actor.created", actorSubject, struct {
			Actor wire.Actor `json:"actor"`
		}{wire.Actor{ID: actor.ID, Kind: "human", DisplayName: actor.DisplayName}}, "")
	case actor.Status != "active":
		err = appendEvent("actor.enabled", actorSubject, struct{}{}, "")
	}
	if err != nil {
		return err
	}
	if err := appendEvent("member.added", actorSubject, struct {
		Role string `json:"role"`
	}{inv.Role}, "", store.ControlPlaneTarget); err != nil {
		return err
	}
	return appendEvent("invitation.accepted", store.Subject{Kind: "invitation", ID: inv.ID}, struct {
		ActorID string `json:"actor_id"`
	}{actor.ID}, store.VisibilityAdmins)
}
