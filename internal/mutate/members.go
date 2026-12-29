package mutate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/meadowboard/server/internal/events"
	"github.com/meadowboard/server/internal/store"
)

// MemberDirectory is the control plane's view of a workspace's members,
// for membership mutations (specs/members.md). *store.DB (control plane)
// implements it.
type MemberDirectory interface {
	events.MemberDirectory
	CountWorkspaceOwners(ctx context.Context, workspaceID string) (int, error)
	GetAccount(ctx context.Context, id string) (store.Account, error)
	IsMemberEmail(ctx context.Context, workspaceID, email string) (bool, error)
}

var errNoMemberDirectory = Reject(http.StatusNotImplemented, "mutation.not_implemented")

// memberMutations change workspace_members or accounts in the control plane, after
// their transaction commits.
var memberMutations = []string{"changeMemberRole", "removeMember", "erasePerson"}

// emitMemberChange appends a membership event with an outbox row for the
// control plane.
func (m *Mutation) emitMemberChange(ctx context.Context, eventType, actorID string, payload any) error {
	if !slices.Contains(m.Spec.Events, eventType) {
		return fmt.Errorf("mutate: %s may not emit %s", m.Request.Name, eventType)
	}
	return m.emitTo(ctx, eventType, agentSubject(actorID), payload, "", "", store.ControlPlaneTarget)
}

// memberChangeStart serialises membership changes, applies the ones still
// pending so the control plane is current, and returns the target human
// actor with their role ("" when they are not a member).
func memberChangeStart(ctx context.Context, m *Mutation, actorID string) (store.Actor, string, error) {
	if m.exec.Members == nil {
		return store.Actor{}, "", errNoMemberDirectory
	}
	if err := m.Tx.LockMemberChanges(ctx); err != nil {
		return store.Actor{}, "", err
	}
	if err := events.ApplyMemberChanges(ctx, m.DB, m.exec.Members, m.exec.WorkspaceID, m.Now); err != nil {
		return store.Actor{}, "", err
	}
	a, err := m.DB.GetActor(ctx, actorID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && a.Kind != "human") {
		return store.Actor{}, "", NotFound("actor")
	}
	if err != nil {
		return store.Actor{}, "", err
	}
	role, err := m.RoleOf(ctx, a)
	if errors.Is(err, store.ErrNotFound) {
		return a, "", nil
	}
	return a, role, err
}

// lastOwner reports whether the workspace has at most one owner.
func lastOwner(ctx context.Context, m *Mutation) (bool, error) {
	n, err := m.exec.Members.CountWorkspaceOwners(ctx, m.exec.WorkspaceID)
	return n <= 1, err
}

type roleChange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// changeMemberRole implements specs/mutations/changeMemberRole.md.
func changeMemberRole(ctx context.Context, m *Mutation) error {
	var a struct {
		ActorID string `json:"actor_id"`
		Role    string `json:"role"`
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
	target, role, err := memberChangeStart(ctx, m, a.ActorID)
	if err != nil {
		return err
	}
	if role == "" {
		return NotFound("actor")
	}
	if role == a.Role {
		return nil
	}
	if (role == "owner" || a.Role == "owner") && m.Caller.Viewer.Role != "owner" {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	if role == "owner" {
		last, err := lastOwner(ctx, m)
		if err != nil {
			return err
		}
		if last {
			return Reject(http.StatusUnprocessableEntity, "member.last_owner")
		}
	}
	return m.emitMemberChange(ctx, "member.role_changed", target.ID, struct {
		Changes struct {
			Role roleChange `json:"role"`
		} `json:"changes"`
	}{Changes: struct {
		Role roleChange `json:"role"`
	}{roleChange{role, a.Role}}})
}

// removeMember implements specs/mutations/removeMember.md.
func removeMember(ctx context.Context, m *Mutation) error {
	var a struct {
		ActorID string `json:"actor_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	self := a.ActorID == m.Caller.Actor.ID
	if err := requireSession(m); err != nil {
		return err
	}
	if !self && !privileged(m) {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	target, role, err := memberChangeStart(ctx, m, a.ActorID)
	if err != nil {
		return err
	}
	if role == "" {
		return nil
	}
	if role == "owner" {
		if !self && m.Caller.Viewer.Role != "owner" {
			return Reject(http.StatusForbidden, "permission.denied")
		}
		last, err := lastOwner(ctx, m)
		if err != nil {
			return err
		}
		if last {
			return Reject(http.StatusUnprocessableEntity, "member.last_owner")
		}
	}
	if err := m.emitMemberChange(ctx, "member.removed", target.ID, struct{}{}); err != nil {
		return err
	}
	if target.Status == "disabled" {
		return nil
	}
	if err := m.Tx.SetActorStatus(ctx, target.ID, "disabled", m.Now); err != nil {
		return err
	}
	return m.Emit(ctx, "actor.disabled", agentSubject(target.ID), struct{}{})
}
