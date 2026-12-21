package mutate

import (
	"context"
	"time"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// DefaultLeaseMinutes is how long a claim holds when claimItem names no
// lease (specs/mutations/claimItem.md).
const DefaultLeaseMinutes = 30

type claimItemArgs struct {
	ItemID       string `json:"item_id"`
	LeaseMinutes *int   `json:"lease_minutes"`
}

// activeClaim reports whether someone holds an unexpired claim on it.
func activeClaim(it store.Item, now time.Time) bool {
	return it.ClaimedBy != "" && it.ClaimExpiresAt != nil && it.ClaimExpiresAt.After(now)
}

// claimItem implements specs/mutations/claimItem.md.
func claimItem(ctx context.Context, m *Mutation) error {
	var a claimItemArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	lease := DefaultLeaseMinutes
	if a.LeaseMinutes != nil {
		lease = *a.LeaseMinutes
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	if it.ArchivedAt != nil {
		return m.Reject("item.archived")
	}
	actor := m.Caller.Actor.ID
	if activeClaim(it, m.Now) && it.ClaimedBy != actor {
		return m.Reject("item.claimed")
	}
	claim := &store.Claim{ActorID: actor, ExpiresAt: m.Now.Add(time.Duration(lease) * time.Minute).UTC()}
	version, err := m.Tx.UpdateItem(ctx, it.ID, store.ItemChanges{Claim: &claim}, m.Now)
	if err != nil {
		return err
	}
	changes := map[string]fieldChange{"claim_expires_at": {From: utcPtrAny(it.ClaimExpiresAt), To: claim.ExpiresAt}}
	if it.ClaimedBy != actor {
		changes["claimed_by_actor_id"] = fieldChange{From: wire.Nullable(it.ClaimedBy), To: actor}
	}
	return m.Emit(ctx, "item.updated", itemSubject(it), itemUpdatedPayload{Changes: changes, Version: version})
}

type releaseClaimArgs struct {
	ItemID string `json:"item_id"`
}

// releaseClaim implements specs/mutations/releaseClaim.md.
func releaseClaim(ctx context.Context, m *Mutation) error {
	var a releaseClaimArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	if it.ClaimedBy == "" {
		return nil
	}
	// A person may take back an item from anyone; agents and apps release
	// only their own claims, or lapsed ones.
	if it.ClaimedBy != m.Caller.Actor.ID && m.Caller.Actor.Kind != "human" && activeClaim(it, m.Now) {
		return m.Reject("item.claimed")
	}
	var none *store.Claim
	version, err := m.Tx.UpdateItem(ctx, it.ID, store.ItemChanges{Claim: &none}, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "item.updated", itemSubject(it), itemUpdatedPayload{Changes: map[string]fieldChange{
		"claimed_by_actor_id": {From: it.ClaimedBy, To: nil},
		"claim_expires_at":    {From: utcPtrAny(it.ClaimExpiresAt), To: nil},
	}, Version: version})
}

// utcPtrAny is t in UTC, or nil, for an event payload.
func utcPtrAny(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC()
}
