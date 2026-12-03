package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/mutate"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
)

func (e *proposalsEnv) setRole(accountID, role string) {
	e.api.opts.Directory.(fakeDirectory)["role:"+accountID] = store.WorkspaceBySlug{Status: role}
}

func (e *proposalsEnv) roleOfAccount(accountID string) string {
	return e.api.opts.Directory.(fakeDirectory)["role:"+accountID].Status
}

func TestChangeMemberRole(t *testing.T) {
	env := newProposalsEnv(t)
	env.setRole(testHumanAccount, "admin")

	wantApplied(t, env.asSession(t, testHumanID, "admin", "changeMemberRole", map[string]any{"actor_id": reviewerID, "role": "admin"}))
	if got := env.roleOfAccount(reviewerAccount); got != "admin" {
		t.Fatalf("Grace's role = %q", got)
	}
	ev := env.lastEvent(t, "member.role_changed")
	if ev.Subject.Kind != "actor" || ev.Subject.ID != reviewerID || !strings.Contains(string(ev.Payload), `"from": "member"`) || !strings.Contains(string(ev.Payload), `"to": "admin"`) {
		t.Fatalf("event = %+v %s", ev, ev.Payload)
	}
	// The change reached the control plane, so nothing is pending.
	if pending, err := env.db.PendingMemberChanges(t.Context(), 10); err != nil || len(pending) != 0 {
		t.Fatalf("pending = %+v, %v", pending, err)
	}
	// The same role again changes nothing.
	before := env.lastEvent(t, "member.role_changed").Seq
	wantApplied(t, env.asSession(t, testHumanID, "admin", "changeMemberRole", map[string]any{"actor_id": reviewerID, "role": "admin"}))
	if env.lastEvent(t, "member.role_changed").Seq != before {
		t.Fatal("an unchanged role emitted an event")
	}

	// Only owners give or take the owner role, and members change nothing.
	wantRejected(t, env.asSession(t, testHumanID, "admin", "changeMemberRole", map[string]any{"actor_id": reviewerID, "role": "owner"}), "permission.denied")
	wantRejected(t, env.asSession(t, reviewerID, "member", "changeMemberRole", map[string]any{"actor_id": testHumanID, "role": "guest"}), "permission.denied")
	// Agents and tokens are refused, and agents aren't members.
	assertProblem(t, env.send(t, "changeMemberRole", map[string]any{"actor_id": reviewerID, "role": "guest"}), http.StatusForbidden, "permission.denied")
	wantRejected(t, env.asSession(t, testHumanID, "admin", "changeMemberRole", map[string]any{"actor_id": testAgentID, "role": "guest"}), "actor.not_found")

	// An owner hands over ownership, but the last owner can't step down.
	env.setRole(testHumanAccount, "owner")
	wantRejected(t, env.asSession(t, testHumanID, "owner", "changeMemberRole", map[string]any{"actor_id": testHumanID, "role": "admin"}), "member.last_owner")
	wantApplied(t, env.asSession(t, testHumanID, "owner", "changeMemberRole", map[string]any{"actor_id": reviewerID, "role": "owner"}))
	wantApplied(t, env.asSession(t, testHumanID, "owner", "changeMemberRole", map[string]any{"actor_id": testHumanID, "role": "member"}))
	if env.roleOfAccount(reviewerAccount) != "owner" || env.roleOfAccount(testHumanAccount) != "member" {
		t.Fatalf("roles = %q, %q", env.roleOfAccount(reviewerAccount), env.roleOfAccount(testHumanAccount))
	}
}

func TestRemoveMember(t *testing.T) {
	env := newProposalsEnv(t)
	env.setRole(testHumanAccount, "owner")

	// A member can't remove others, but may leave.
	wantRejected(t, env.asSession(t, reviewerID, "member", "removeMember", map[string]any{"actor_id": testHumanID}), "permission.denied")
	wantApplied(t, env.asSession(t, reviewerID, "member", "removeMember", map[string]any{"actor_id": reviewerID}))
	if _, ok := env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount]; ok {
		t.Fatal("Grace is still a member")
	}
	grace, err := env.db.GetActor(t.Context(), reviewerID)
	if err != nil || grace.Status != "disabled" {
		t.Fatalf("Grace = %+v, %v", grace, err)
	}
	if ev := env.lastEvent(t, "actor.disabled"); ev.Subject.ID != reviewerID {
		t.Fatalf("actor.disabled = %+v", ev)
	}
	removed := env.lastEvent(t, "member.removed")
	if removed.Subject.ID != reviewerID || removed.ActorID != reviewerID {
		t.Fatalf("member.removed = %+v", removed)
	}
	// Her token stops working.
	if rec := env.get("/v1/me", "Bearer "+env.reviewer); rec.Code != http.StatusUnauthorized {
		t.Fatalf("Grace's token = %d", rec.Code)
	}
	// Removing someone who isn't a member is applied without an event.
	wantApplied(t, env.asSession(t, testHumanID, "owner", "removeMember", map[string]any{"actor_id": reviewerID}))
	if env.lastEvent(t, "member.removed").Seq != removed.Seq {
		t.Fatal("removing a non-member emitted an event")
	}
	// The last owner stays.
	wantRejected(t, env.asSession(t, testHumanID, "owner", "removeMember", map[string]any{"actor_id": testHumanID}), "member.last_owner")
}

// A change committed but not applied, because the control plane was
// unreachable, is applied by the next membership change first.
func TestMemberChanges_PendingChangesApplyFirst(t *testing.T) {
	env := newProposalsEnv(t)
	env.setRole(testHumanAccount, "owner")
	dir := env.api.opts.Directory.(fakeDirectory)
	dir["down"] = store.WorkspaceBySlug{}
	catalog, err := spec.Mutations()
	if err != nil {
		t.Fatal(err)
	}
	ada, _ := env.db.GetActor(t.Context(), testHumanID)
	ex := env.api.executor(Workspace{DB: env.db}, catalog)
	_, err = ex.Submit(t.Context(), mutate.Caller{Actor: ada, Viewer: store.Viewer{ActorID: testHumanID, PrincipalID: testHumanID, Role: "owner", AllScopes: true, Now: env.clock.Now()}},
		mutate.Request{ClientMutationID: mutationID(900), Name: "changeMemberRole", Version: 1, Args: json.RawMessage(`{"actor_id":"` + reviewerID + `","role":"owner"}`)})
	if err == nil {
		t.Fatal("the change was reported applied while the control plane was down")
	}
	if pending, err := env.db.PendingMemberChanges(t.Context(), 10); err != nil || len(pending) != 1 || env.roleOfAccount(reviewerAccount) != "member" {
		t.Fatalf("pending = %+v, %v; Grace is %s", pending, err, env.roleOfAccount(reviewerAccount))
	}
	delete(dir, "down")

	// With the pending change applied first, Grace is an owner, so Ada is
	// not the last one and may step down.
	wantApplied(t, env.asSession(t, testHumanID, "owner", "changeMemberRole", map[string]any{"actor_id": testHumanID, "role": "admin"}))
	if env.roleOfAccount(reviewerAccount) != "owner" || env.roleOfAccount(testHumanAccount) != "admin" {
		t.Fatalf("roles = %q, %q", env.roleOfAccount(reviewerAccount), env.roleOfAccount(testHumanAccount))
	}
}
