package mutate

import (
	"context"
	"errors"
	"time"

	"github.com/meadowboard/server/internal/store"
)

// requireExplicitAccess rejects callers without explicit access to the
// item (specs/permissions.md#writes).
func requireExplicitAccess(ctx context.Context, m *Mutation, it store.Item) error {
	ok, err := m.Tx.HasExplicitAccess(ctx, m.Caller.Viewer, it.ID)
	if err != nil {
		return err
	}
	if !ok {
		return m.Reject("item.confidential_not_allowed")
	}
	return nil
}

type setConfidentialArgs struct {
	ItemID       string     `json:"item_id"`
	Confidential bool       `json:"confidential"`
	EmbargoUntil *time.Time `json:"embargo_until"`
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

// setConfidential implements specs/mutations/setConfidential.md.
func setConfidential(ctx context.Context, m *Mutation) error {
	var a setConfidentialArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if a.EmbargoUntil != nil {
		t := a.EmbargoUntil.UTC().Truncate(time.Microsecond) // as stored
		a.EmbargoUntil = &t
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	if err := requireExplicitAccess(ctx, m, it); err != nil {
		return err
	}
	if err := checkConflicts(ctx, m, it, map[string]any{"confidential": it.Confidential, "embargo_until": it.EmbargoUntil}); err != nil {
		return err
	}
	changes := map[string]fieldChange{}
	if a.Confidential != it.Confidential {
		changes["confidential"] = fieldChange{From: it.Confidential, To: a.Confidential}
	}
	if !sameTime(a.EmbargoUntil, it.EmbargoUntil) {
		changes["embargo_until"] = fieldChange{From: it.EmbargoUntil, To: a.EmbargoUntil}
	}
	if len(changes) == 0 {
		return nil
	}
	version, err := m.Tx.SetConfidentiality(ctx, it.ID, a.Confidential, a.EmbargoUntil, m.Now)
	if err != nil {
		return err
	}
	// Recipients that lose access get access.revoked from the event
	// stream, which checks visibility at delivery time.
	if err := m.Emit(ctx, "item.confidentiality_changed", itemSubject(it), itemUpdatedPayload{Changes: changes, Version: version}); err != nil {
		return err
	}
	restricted := a.Confidential || (a.EmbargoUntil != nil && a.EmbargoUntil.After(m.Now))
	if lose, err := assigneeLosesAccess(ctx, m, it, it.ProjectID, restricted); err != nil || !lose {
		return err
	}
	if version, err = unassign(ctx, m, it.ID); err != nil {
		return err
	}
	return m.Emit(ctx, "item.updated", itemSubject(it), itemUpdatedPayload{
		Changes: map[string]fieldChange{"assignee_actor_id": {From: it.AssigneeActorID, To: nil}}, Version: version,
	})
}

type itemAccessArgs struct {
	ItemID  string `json:"item_id"`
	ActorID string `json:"actor_id"`
}

type itemAccessPayload struct {
	ActorID string `json:"actor_id"`
}

// grantItemAccess implements specs/mutations/grantItemAccess.md.
func grantItemAccess(ctx context.Context, m *Mutation) error {
	return changeItemAccess(ctx, m, true)
}

// revokeItemAccess implements specs/mutations/revokeItemAccess.md.
func revokeItemAccess(ctx context.Context, m *Mutation) error {
	return changeItemAccess(ctx, m, false)
}

func changeItemAccess(ctx context.Context, m *Mutation, grant bool) error {
	var a itemAccessArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	if err := requireExplicitAccess(ctx, m, it); err != nil {
		return err
	}
	var changed bool
	event := "item.access_granted"
	if grant {
		actor, err := m.DB.GetActor(ctx, a.ActorID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && actor.Status != "active") {
			return m.Reject("actor.not_found")
		} else if err != nil {
			return err
		}
		changed, err = m.Tx.GrantItemAccess(ctx, it.ID, a.ActorID, m.Caller.Actor.ID, m.Now)
		if err != nil {
			return err
		}
	} else {
		event = "item.access_revoked"
		if changed, err = m.Tx.RevokeItemAccess(ctx, it.ID, a.ActorID); err != nil {
			return err
		}
	}
	if !changed {
		return nil
	}
	return m.Emit(ctx, event, itemSubject(it), itemAccessPayload{ActorID: a.ActorID})
}
