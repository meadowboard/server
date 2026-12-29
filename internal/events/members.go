package events

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/meadowboard/server/internal/store"
)

// MemberDirectory is the control plane's side of membership changes.
// *store.DB (control plane) implements it.
type MemberDirectory interface {
	ApplyMemberChange(ctx context.Context, workspaceID, accountID, role string, seq int64, at time.Time) error
	EraseAccount(ctx context.Context, workspaceID, accountID string) error
	AddMember(ctx context.Context, workspaceID, accountID, role string, seq int64, at time.Time) error
}

// ApplyMemberChanges applies a workspace's pending membership changes to
// the control plane, in event order (specs/members.md, Where the data
// lives). Applying one twice is harmless.
func ApplyMemberChanges(ctx context.Context, db *store.DB, dir MemberDirectory, workspaceID string, now time.Time) error {
	for {
		changes, err := db.PendingMemberChanges(ctx, 100)
		if err != nil {
			return err
		}
		for _, c := range changes {
			role, add := "", false
			switch c.Type {
			case "member.added":
				var p struct {
					Role string `json:"role"`
				}
				if err := json.Unmarshal(c.Payload, &p); err != nil || p.Role == "" {
					return fmt.Errorf("events: member change %d has no role", c.Seq)
				}
				// A removal disables the actor. If it already happened,
				// this addition is stale and must not undo it.
				role, add = p.Role, c.ActorStatus == "active"
			case "member.role_changed":
				var p struct {
					Changes struct {
						Role struct {
							To string `json:"to"`
						} `json:"role"`
					} `json:"changes"`
				}
				if err := json.Unmarshal(c.Payload, &p); err != nil || p.Changes.Role.To == "" {
					return fmt.Errorf("events: member change %d has no role", c.Seq)
				}
				role = p.Changes.Role.To
			case "member.removed", "actor.erased":
			default:
				return fmt.Errorf("events: %s is not a member change", c.Type)
			}
			switch {
			case c.AccountID == "":
			case c.Type == "actor.erased":
				if err := dir.EraseAccount(ctx, workspaceID, c.AccountID); err != nil {
					return err
				}
				if err := db.UnlinkAccount(ctx, c.ActorID); err != nil {
					return err
				}
			case c.Type == "member.added":
				if add {
					if err := dir.AddMember(ctx, workspaceID, c.AccountID, role, c.Seq, now); err != nil {
						return err
					}
				}
			default:
				if err := dir.ApplyMemberChange(ctx, workspaceID, c.AccountID, role, c.Seq, now); err != nil {
					return err
				}
			}
			if err := db.MarkOutboxDelivered(ctx, c.Seq, store.ControlPlaneTarget, now); err != nil {
				return err
			}
		}
		if len(changes) < 100 {
			return nil
		}
	}
}

// MemberChangeDeliverer applies the membership changes of every workspace
// that were committed but not yet applied, for example because the
// server stopped in between.
type MemberChangeDeliverer struct {
	Routes    Routes
	Pools     Pools
	Directory MemberDirectory
	Now       func() time.Time
	Log       *slog.Logger
}

// Deliver applies every workspace's pending changes once. It reports
// whether all of them were applied; failures are logged.
func (d *MemberChangeDeliverer) Deliver(ctx context.Context) bool {
	routes, err := d.Routes.ListMigratableWorkspaces(ctx)
	if err != nil {
		d.Log.Error("member changes not applied", "error", err)
		return false
	}
	ok := true
	for _, r := range routes {
		db, err := d.Pools.Get(ctx, r.ID, r.DSNRef)
		if err == nil {
			err = ApplyMemberChanges(ctx, db, d.Directory, r.ID, d.Now())
		}
		if err != nil {
			ok = false
			if ctx.Err() != nil {
				return false
			}
			d.Log.Error("member changes not applied", "workspace", r.Slug, "error", err)
		}
	}
	return ok
}

// Run delivers once per interval until ctx ends.
func (d *MemberChangeDeliverer) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			d.Deliver(ctx)
		}
	}
}
