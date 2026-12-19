package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/mutate"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
)

const agentNew = "0193a5e0-0000-7000-8000-00000000f801"

// asSession submits a mutation as a human signed in with a session, which
// agent management needs and access tokens can't stand in for.
func (e *proposalsEnv) asSession(t *testing.T, actorID, role, name string, args map[string]any) mutate.Result {
	t.Helper()
	catalog, err := spec.Mutations()
	if err != nil {
		t.Fatal(err)
	}
	actor, err := e.db.GetActor(context.Background(), actorID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(args)
	e.n++
	viewer := store.Viewer{ActorID: actorID, PrincipalID: actorID, Role: role, AllScopes: true, Now: e.clock.Now()}
	ex := e.api.executor(Workspace{DB: e.db}, catalog)
	res, err := ex.Submit(context.Background(), mutate.Caller{Actor: actor, Viewer: viewer},
		mutate.Request{ClientMutationID: mutationID(e.n), Name: name, Version: 1, Args: raw})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func wantApplied(t *testing.T, res mutate.Result) {
	t.Helper()
	if res.Status != "applied" {
		t.Fatalf("result = %+v", res)
	}
}

func wantRejected(t *testing.T, res mutate.Result, reason string) {
	t.Helper()
	if res.Status != "rejected" || res.ReasonKey != reason {
		t.Fatalf("result = %+v, want %s", res, reason)
	}
}

func newAgentArgs(extra map[string]any) map[string]any {
	args := map[string]any{"agent_id": agentNew, "display_name": "Triage bot", "granted_scopes": []string{"items:write", "items:read"}}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

func TestAgents_CreateWithinTheCallersLimits(t *testing.T) {
	env := newProposalsEnv(t)

	// Members may not give more than they are allowed to.
	for name, extra := range map[string]map[string]any{
		"autonomy auto":     {"autonomy_level": "auto"},
		"confidential read": {"granted_scopes": []string{"confidential:read"}},
		"another owner":     {"owner_actor_id": reviewerID},
	} {
		t.Run(name, func(t *testing.T) {
			wantRejected(t, env.asSession(t, testHumanID, "member", "createAgent", newAgentArgs(extra)), "agent.grant_not_allowed")
		})
	}
	wantRejected(t, env.asSession(t, testHumanID, "guest", "createAgent", newAgentArgs(nil)), "permission.denied")
	wantRejected(t, env.asSession(t, testHumanID, "admin", "createAgent", newAgentArgs(map[string]any{"owner_actor_id": testAgentID})), "agent.owner_not_human")
	// An access token is not a session, even a human's.
	assertProblem(t, env.send(t, "createAgent", newAgentArgs(nil)), http.StatusForbidden, "permission.denied")

	wantApplied(t, env.asSession(t, testHumanID, "member", "createAgent", newAgentArgs(map[string]any{"model_hint": "  some-model "})))
	ev := env.lastEvent(t, "actor.created")
	var p struct {
		Actor struct{ ID, Kind, DisplayName string } `json:"actor"`
		Agent struct {
			OwnerActorID  string   `json:"owner_actor_id"`
			Description   *string  `json:"description"`
			AutonomyLevel string   `json:"autonomy_level"`
			GrantedScopes []string `json:"granted_scopes"`
			ModelHint     *string  `json:"model_hint"`
		} `json:"agent"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	if p.Actor.ID != agentNew || p.Actor.Kind != "agent" || p.Agent.OwnerActorID != testHumanID || p.Agent.AutonomyLevel != "propose" ||
		p.Agent.Description != nil || *p.Agent.ModelHint != "some-model" || !slices.Equal(p.Agent.GrantedScopes, []string{"items:read", "items:write"}) {
		t.Fatalf("payload = %s", ev.Payload)
	}
	wantRejected(t, env.asSession(t, testHumanID, "member", "createAgent", newAgentArgs(nil)), "mutation.id_conflict")

	// Admins may.
	env.n++
	wantApplied(t, env.asSession(t, testHumanID, "admin", "createAgent", map[string]any{"agent_id": "0193a5e0-0000-7000-8000-00000000f802",
		"display_name": "Auditor", "granted_scopes": []string{"confidential:read"}, "autonomy_level": "auto", "owner_actor_id": reviewerID}))
	if a, err := env.db.GetAgent(context.Background(), "0193a5e0-0000-7000-8000-00000000f802"); err != nil || a.OwnerActorID != reviewerID || a.AutonomyLevel != "auto" {
		t.Fatalf("agent = %+v, %v", a, err)
	}
}

func TestAgents_UpdateRevokesTokensThatLostAScope(t *testing.T) {
	env := newProposalsEnv(t)
	readOnly := env.issue(t, testAgentID, testHumanID, "items:read")

	wantRejected(t, env.asSession(t, reviewerID, "member", "updateAgent", map[string]any{"agent_id": testAgentID, "fields": map[string]any{"display_name": "x"}}), "agent.not_allowed")
	wantRejected(t, env.asSession(t, testHumanID, "member", "updateAgent", map[string]any{"agent_id": agentNew, "fields": map[string]any{"display_name": "x"}}), "agent.not_found")
	wantRejected(t, env.asSession(t, testHumanID, "member", "updateAgent", map[string]any{"agent_id": testAgentID, "fields": map[string]any{"autonomy_level": "auto"}}), "agent.grant_not_allowed")

	wantApplied(t, env.asSession(t, testHumanID, "member", "updateAgent", map[string]any{"agent_id": testAgentID,
		"fields": map[string]any{"display_name": "Renamed", "granted_scopes": []string{"items:read"}}}))
	ev := env.lastEvent(t, "agent.updated")
	var p struct {
		Changes map[string]struct{ From, To any } `json:"changes"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	if p.Changes["display_name"].To != "Renamed" || len(p.Changes) != 2 {
		t.Fatalf("payload = %s", ev.Payload)
	}
	if rec := env.get("/v1/me", "Bearer "+env.agent); rec.Code != http.StatusUnauthorized {
		t.Fatalf("token with a removed scope = %d", rec.Code)
	}
	if rec := env.get("/v1/me", "Bearer "+readOnly); rec.Code != http.StatusOK {
		t.Fatalf("token within the new scopes = %d", rec.Code)
	}
	if ev := env.lastEvent(t, "token.revoked"); ev.Visibility != "admins" {
		t.Fatalf("token.revoked visibility = %q", ev.Visibility)
	}

	// A new owner invalidates every token, since tokens act on the owner's behalf.
	wantApplied(t, env.asSession(t, testHumanID, "admin", "updateAgent", map[string]any{"agent_id": testAgentID, "fields": map[string]any{"owner_actor_id": reviewerID}}))
	if rec := env.get("/v1/me", "Bearer "+readOnly); rec.Code != http.StatusUnauthorized {
		t.Fatalf("token after an owner change = %d", rec.Code)
	}
	// Nothing to change is applied without an event.
	before := env.lastEvent(t, "agent.updated").Seq
	wantApplied(t, env.asSession(t, reviewerID, "member", "updateAgent", map[string]any{"agent_id": testAgentID, "fields": map[string]any{"display_name": "Renamed"}}))
	if env.lastEvent(t, "agent.updated").Seq != before {
		t.Fatal("a no-op update emitted an event")
	}
}

func TestAgents_DisableRevokesCredentialsAndProposals(t *testing.T) {
	env := newProposalsEnv(t)
	res := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}, 1))
	if res.Status != "proposed" {
		t.Fatalf("result = %+v", res)
	}

	wantRejected(t, env.asSession(t, reviewerID, "member", "disableAgent", map[string]any{"agent_id": testAgentID}), "agent.not_allowed")
	wantApplied(t, env.asSession(t, testHumanID, "member", "disableAgent", map[string]any{"agent_id": testAgentID}))
	disabled := env.lastEvent(t, "actor.disabled")
	if env.proposal(t, res.ProposalID).Status != "superseded" {
		t.Fatal("open proposal was not superseded")
	}
	env.lastEvent(t, "proposal.superseded")
	env.lastEvent(t, "token.revoked")

	wantApplied(t, env.asSession(t, testHumanID, "member", "disableAgent", map[string]any{"agent_id": testAgentID}))
	if env.lastEvent(t, "actor.disabled").Seq != disabled.Seq {
		t.Fatal("disabling again emitted an event")
	}

	wantApplied(t, env.asSession(t, testHumanID, "member", "enableAgent", map[string]any{"agent_id": testAgentID}))
	env.lastEvent(t, "actor.enabled")
	// Credentials are not restored.
	if rec := env.get("/v1/me", "Bearer "+env.agent); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old token after enable = %d", rec.Code)
	}
}

// An admin's grant of auto or confidential:read covers the scopes the admin
// chose; a member-owner may narrow them but not widen them.
func TestAgents_MemberCannotWidenAnAdminGrant(t *testing.T) {
	env := newProposalsEnv(t)
	wantApplied(t, env.asSession(t, reviewerID, "admin", "updateAgent", map[string]any{"agent_id": testAgentID,
		"fields": map[string]any{"autonomy_level": "auto", "granted_scopes": []string{"items:read", "comments:write"}}}))
	wantRejected(t, env.asSession(t, testHumanID, "member", "updateAgent", map[string]any{"agent_id": testAgentID,
		"fields": map[string]any{"granted_scopes": []string{"items:read", "comments:write", "items:write"}}}), "agent.grant_not_allowed")
	wantApplied(t, env.asSession(t, testHumanID, "member", "updateAgent", map[string]any{"agent_id": testAgentID,
		"fields": map[string]any{"granted_scopes": []string{"items:read"}}}))
	wantApplied(t, env.asSession(t, testHumanID, "member", "updateAgent", map[string]any{"agent_id": testAgentID,
		"fields": map[string]any{"autonomy_level": "propose"}}))
	wantApplied(t, env.asSession(t, testHumanID, "member", "updateAgent", map[string]any{"agent_id": testAgentID,
		"fields": map[string]any{"granted_scopes": []string{"items:read", "items:write"}}}))
}

// A built-in agent can be disabled and enabled, but not changed, given
// credentials or picked on the consent screen.
func TestAgents_Builtin(t *testing.T) {
	env := newProposalsEnv(t)
	kind := "setup_assistant"
	err := env.db.InTx(context.Background(), func(tx *store.Tx) error {
		return tx.InsertAgentRecord(context.Background(), store.AgentRecord{
			Agent:       store.Agent{ActorID: agentNew, OwnerActorID: testHumanID, AutonomyLevel: "propose", GrantedScopes: []string{"config:propose", "projects:read"}, Builtin: &kind},
			DisplayName: "Setup assistant", Status: "active",
		}, env.clock.Now())
	})
	if err != nil {
		t.Fatal(err)
	}
	// One built-in agent of a kind per person.
	err = env.db.InTx(context.Background(), func(tx *store.Tx) error {
		return tx.InsertAgentRecord(context.Background(), store.AgentRecord{
			Agent:       store.Agent{ActorID: "0193a5e0-0000-7000-8000-00000000f802", OwnerActorID: testHumanID, AutonomyLevel: "propose", Builtin: &kind},
			DisplayName: "Setup assistant", Status: "active",
		}, env.clock.Now())
	})
	if err == nil {
		t.Fatal("a person got two setup assistants")
	}

	ag, err := env.db.GetAgentListing(context.Background(), agentNew)
	if err != nil || ag.Builtin == nil || *ag.Builtin != kind {
		t.Fatalf("listing = %+v, %v", ag, err)
	}
	var got agentResponse
	if code := env.getJSON(t, "/v1/agents/"+agentNew, env.issue(t, testHumanID, "", "members:read"), &got); code != http.StatusOK {
		t.Fatalf("get = %d", code)
	}

	wantRejected(t, env.asSession(t, testHumanID, "admin", "updateAgent", map[string]any{"agent_id": agentNew, "fields": map[string]any{"granted_scopes": []string{"items:write"}}}), "agent.builtin")
	assertProblem(t, env.rotateSecret(t, testHumanID, "admin", agentNew, ""), http.StatusForbidden, "agent.builtin")
	wantApplied(t, env.asSession(t, testHumanID, "member", "disableAgent", map[string]any{"agent_id": agentNew}))
	wantApplied(t, env.asSession(t, testHumanID, "member", "enableAgent", map[string]any{"agent_id": agentNew}))

	actor, err := env.db.GetActor(context.Background(), testHumanID)
	if err != nil {
		t.Fatal(err)
	}
	p := Principal{Actor: actor, OnBehalfOfID: testHumanID, Role: "admin", AllScopes: true}
	if ok, err := env.api.ownsActiveAgent(context.Background(), Workspace{DB: env.db}, p, agentNew); err != nil || ok {
		t.Fatalf("the consent screen accepts a built-in agent: %v %v", ok, err)
	}
	if ok, err := env.api.ownsActiveAgent(context.Background(), Workspace{DB: env.db}, p, testAgentID); err != nil || !ok {
		t.Fatalf("the consent screen refuses the person's own agent: %v %v", ok, err)
	}
}

func TestAgents_PauseRejectsWritesUntilResumed(t *testing.T) {
	env := newProposalsEnv(t)
	first := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}, 1))
	if first.Status != "proposed" {
		t.Fatalf("result = %+v", first)
	}

	wantRejected(t, env.asSession(t, reviewerID, "member", "pauseAgent", map[string]any{"agent_id": testAgentID}), "agent.not_allowed")
	wantRejected(t, env.asSession(t, testHumanID, "member", "pauseAgent", map[string]any{"agent_id": "0193a5e0-0000-7000-8000-00000000f999"}), "agent.not_found")
	assertProblem(t, env.as(t, env.agent, "pauseAgent", map[string]any{"agent_id": testAgentID}), http.StatusForbidden, "permission.denied")
	wantApplied(t, env.asSession(t, testHumanID, "member", "pauseAgent", map[string]any{"agent_id": testAgentID}))
	paused := env.lastEvent(t, "agent.paused")
	if paused.Subject.ID != testAgentID {
		t.Fatalf("agent.paused = %+v", paused)
	}

	// Every write is refused, proposals included; reads and tokens keep working.
	assertProblem(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}, 1), http.StatusForbidden, "agent.paused")
	if rec := env.get("/v1/me", "Bearer "+env.agent); rec.Code != http.StatusOK {
		t.Fatalf("read while paused = %d", rec.Code)
	}
	// Its open proposals stay for people to decide.
	if env.proposal(t, first.ProposalID).Status != "open" {
		t.Fatal("pausing changed an open proposal")
	}
	var got struct {
		PausedAt *time.Time `json:"paused_at"`
	}
	if code := env.getJSON(t, "/v1/agents/"+testAgentID, env.issue(t, testHumanID, "", "members:read"), &got); code != http.StatusOK || got.PausedAt == nil {
		t.Fatalf("agent while paused = %d %+v", code, got)
	}

	// Pausing again changes nothing.
	wantApplied(t, env.asSession(t, testHumanID, "member", "pauseAgent", map[string]any{"agent_id": testAgentID}))
	if env.lastEvent(t, "agent.paused").Seq != paused.Seq {
		t.Fatal("pausing again emitted an event")
	}

	wantApplied(t, env.asSession(t, testHumanID, "member", "resumeAgent", map[string]any{"agent_id": testAgentID}))
	resumed := env.lastEvent(t, "agent.resumed")
	wantApplied(t, env.asSession(t, testHumanID, "member", "resumeAgent", map[string]any{"agent_id": testAgentID}))
	if env.lastEvent(t, "agent.resumed").Seq != resumed.Seq {
		t.Fatal("resuming again emitted an event")
	}
	if res := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}, 1)); res.Status != "proposed" {
		t.Fatalf("after resume = %+v", res)
	}
	got.PausedAt = nil
	if env.getJSON(t, "/v1/agents/"+testAgentID, env.issue(t, testHumanID, "", "members:read"), &got); got.PausedAt != nil {
		t.Fatalf("paused_at after resume = %v", got.PausedAt)
	}
}
