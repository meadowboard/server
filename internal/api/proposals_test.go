package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

const (
	reviewerID      = "0193a5e0-0000-7000-8000-00000000a005"
	reviewerAccount = "0193a5e0-0000-7000-8000-00000000b005"
	proposal1       = "0193a5e0-0000-7000-8000-00000000f201"
)

// proposalsEnv adds an agent owned by the test human, and a second human
// who reviews what the agent proposes.
type proposalsEnv struct {
	*itemsEnv
	agent    string // token of the agent, acting for the test human
	reviewer string // session-like token of the reviewer
}

func newProposalsEnv(t *testing.T, agentScopes ...string) *proposalsEnv {
	t.Helper()
	env := &proposalsEnv{itemsEnv: newItemsEnv(t)}
	env.withAgentClient(t, "items:read", "items:write", "items:propose", "confidential:read")
	ctx := context.Background()
	if err := env.db.InTx(ctx, func(tx *store.Tx) error {
		return tx.InsertActor(ctx, store.Actor{ID: reviewerID, Kind: "human", AccountID: reviewerAccount, DisplayName: "Grace", Status: "active"}, env.clock.Now())
	}); err != nil {
		t.Fatal(err)
	}
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "member"}
	if len(agentScopes) == 0 {
		agentScopes = []string{"items:read", "items:write"}
	}
	env.agent = env.issue(t, testAgentID, testHumanID, agentScopes...)
	env.reviewer = env.issue(t, reviewerID, "", "items:read", "items:write")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x"}))
	return env
}

func (e *proposalsEnv) as(t *testing.T, token, name string, args map[string]any, base ...int64) *httptest.ResponseRecorder {
	t.Helper()
	e.n++
	body := map[string]any{"client_mutation_id": mutationID(e.n), "name": name, "version": 1, "args": args}
	if len(base) == 1 {
		body["base"] = map[string]any{"item_version": base[0]}
	}
	return e.mutate(t, token, body)
}

func (e *proposalsEnv) proposal(t *testing.T, id string) store.Proposal {
	t.Helper()
	p, err := e.db.GetProposal(context.Background(), store.Viewer{ActorID: testHumanID, Role: "owner", AllScopes: true, Now: e.clock.Now()}, id)
	if err != nil {
		t.Fatalf("GetProposal: %v", err)
	}
	return p
}

func TestProposal_AgentBelowAutonomyProposesAndAReviewerApproves(t *testing.T) {
	env := newProposalsEnv(t)
	done := env.statuses["done"]

	res := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": done}, 1))
	if res.Status != "proposed" || res.ProposalID == "" {
		t.Fatalf("result = %+v", res)
	}
	if got := env.item(t, item1).Item.StatusID; got == done {
		t.Fatal("a proposal changed the item")
	}
	created := env.lastEvent(t, "proposal.created")
	if created.Subject.Kind != "proposal" || created.Subject.ID != res.ProposalID || created.ActorID != testAgentID || created.OnBehalfOfID != testHumanID {
		t.Fatalf("proposal.created = %+v", created)
	}
	var payload struct {
		Proposal struct {
			ItemID   string `json:"item_id"`
			Status   string `json:"status"`
			Mutation struct {
				Name string `json:"name"`
				Base struct {
					ItemVersion int64 `json:"item_version"`
				} `json:"base"`
			} `json:"mutation"`
		} `json:"proposal"`
	}
	_ = json.Unmarshal(created.Payload, &payload)
	if payload.Proposal.ItemID != item1 || payload.Proposal.Status != "open" || payload.Proposal.Mutation.Name != "setStatus" || payload.Proposal.Mutation.Base.ItemVersion != 1 {
		t.Fatalf("payload = %s", created.Payload)
	}

	// The human the agent acts for may not review it.
	assertProblem(t, env.send(t, "approveProposal", map[string]any{"proposal_id": res.ProposalID}), 403, "proposal.self_review")

	approved := decodeResult(t, env.as(t, env.reviewer, "approveProposal", map[string]any{"proposal_id": res.ProposalID, "note_md": "Thanks <i>bot</i>"}))
	if approved.Status != "applied" {
		t.Fatalf("approve = %+v", approved)
	}
	if got := env.item(t, item1).Item.StatusID; got != done {
		t.Fatalf("status = %s, want done", got)
	}
	updated := env.lastEvent(t, "item.updated")
	if updated.ActorID != testAgentID || updated.OnBehalfOfID != testHumanID || updated.Mutation == nil || updated.Mutation.Name != "approveProposal" || updated.Seq != approved.Seq {
		t.Fatalf("item.updated = %+v (approval seq %d)", updated, approved.Seq)
	}
	ev := env.lastEvent(t, "proposal.approved")
	if ev.ActorID != reviewerID || ev.Seq >= updated.Seq {
		t.Fatalf("proposal.approved = %+v", ev)
	}
	var note struct {
		ReviewedBy string `json:"reviewed_by_actor_id"`
		NoteMD     string `json:"note_md"`
	}
	_ = json.Unmarshal(ev.Payload, &note)
	if note.ReviewedBy != reviewerID || note.NoteMD != "Thanks bot" {
		t.Fatalf("payload = %s", ev.Payload)
	}
	if p := env.proposal(t, res.ProposalID); p.Status != "approved" || p.ReviewedBy != reviewerID {
		t.Fatalf("proposal = %+v", p)
	}
	assertProblem(t, env.as(t, env.reviewer, "approveProposal", map[string]any{"proposal_id": res.ProposalID}), 422, "proposal.not_open")
}

func TestApproveProposal_WithEditedArgs(t *testing.T) {
	env := newProposalsEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "y"}))
	done, started := env.statuses["done"], env.statuses["in_progress"]
	res := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": done}, 1))
	if res.Status != "proposed" {
		t.Fatalf("result = %+v", res)
	}
	approve := func(args map[string]any) map[string]any {
		return map[string]any{"proposal_id": res.ProposalID, "args": args}
	}

	// The edit must be valid args of the proposed mutation, about the same item.
	assertProblem(t, env.as(t, env.reviewer, "approveProposal", approve(map[string]any{"item_id": item1})), 400, "mutation.args_invalid")
	assertProblem(t, env.as(t, env.reviewer, "approveProposal", approve(map[string]any{"item_id": item2, "status_id": started})), 422, "proposal.edit_target_changed")
	if p := env.proposal(t, res.ProposalID); p.Status != "open" {
		t.Fatalf("proposal after a rejected edit = %+v", p)
	}

	approved := decodeResult(t, env.as(t, env.reviewer, "approveProposal", approve(map[string]any{"item_id": item1, "status_id": started})))
	if approved.Status != "applied" {
		t.Fatalf("approve = %+v", approved)
	}
	if got := env.item(t, item1).Item.StatusID; got != started {
		t.Fatalf("status = %s, want the edited one", got)
	}
	updated := env.lastEvent(t, "item.updated")
	if updated.ActorID != testAgentID || updated.OnBehalfOfID != testHumanID {
		t.Fatalf("item.updated = %+v", updated)
	}
	var payload struct {
		EditedArgs struct {
			StatusID string `json:"status_id"`
		} `json:"edited_args"`
	}
	ev := env.lastEvent(t, "proposal.approved")
	if err := json.Unmarshal(ev.Payload, &payload); err != nil || payload.EditedArgs.StatusID != started {
		t.Fatalf("proposal.approved payload = %s", ev.Payload)
	}
	// The proposal keeps what was proposed.
	if p := env.proposal(t, res.ProposalID); p.Status != "approved" || !json.Valid(p.MutationArgs) || string(p.MutationArgs) == "" {
		t.Fatalf("proposal = %+v", p)
	} else {
		var proposed struct {
			StatusID string `json:"status_id"`
		}
		_ = json.Unmarshal(p.MutationArgs, &proposed)
		if proposed.StatusID != done {
			t.Fatalf("stored args = %s", p.MutationArgs)
		}
	}
}

func TestProposal_ProposeOnlyTokensAlwaysPropose(t *testing.T) {
	env := newProposalsEnv(t, "items:read", "items:propose", "projects:read")
	env.setAutonomy(t, "auto")

	res := decodeResult(t, env.as(t, env.agent, "assign", map[string]any{"item_id": item1, "assignee_actor_id": testHumanID}))
	if res.Status != "proposed" {
		t.Fatalf("result = %+v", res)
	}
	// Mutations that can't be proposed still need the scope.
	assertProblem(t, env.as(t, env.agent, "createProject", createProjectBody(0, "0193a5e0-0000-7000-8000-00000000f002", "APP")["args"].(map[string]any)), 403, "permission.scope_missing")

	// An approval applies it although the token could only propose.
	decodeResult(t, env.as(t, env.reviewer, "approveProposal", map[string]any{"proposal_id": res.ProposalID}))
	if got := env.item(t, item1).Item.AssigneeActorID; got == nil || *got != testHumanID {
		t.Fatalf("assignee = %v", got)
	}
}

func TestCreateProposal_ExplicitProposal(t *testing.T) {
	env := newProposalsEnv(t, "items:read", "items:propose")
	args := func(mutation map[string]any) map[string]any {
		return map[string]any{"proposal_id": proposal1, "mutation": mutation, "rationale_md": "Because"}
	}
	setStatus := map[string]any{"name": "setStatus", "version": 1, "args": map[string]any{"item_id": item1, "status_id": env.statuses["done"]}}

	res := decodeResult(t, env.as(t, env.agent, "createProposal", args(setStatus)))
	if res.Status != "applied" || res.ProposalID != proposal1 {
		t.Fatalf("result = %+v", res)
	}
	if p := env.proposal(t, proposal1); p.Status != "open" || p.RationaleMD == nil || *p.RationaleMD != "Because" || p.ProposerID != testAgentID {
		t.Fatalf("proposal = %+v", p)
	}

	tests := []struct {
		name     string
		mutation map[string]any
		status   int
		reason   string
		detail   string
	}{
		{"same proposal id", setStatus, 400, "mutation.id_conflict", ""},
		{"mutation that can't be proposed", map[string]any{"name": "createProject", "version": 1, "args": map[string]any{}}, 400, "mutation.unknown", ""},
		{"bad proposed args", map[string]any{"name": "setStatus", "version": 1, "args": map[string]any{"item_id": item1}}, 400, "mutation.args_invalid", "/mutation/args/status_id"},
		{"unknown item", map[string]any{"name": "setStatus", "version": 1, "args": map[string]any{"item_id": item2, "status_id": env.statuses["done"]}}, 404, "item.not_found", ""},
		{"unknown project", map[string]any{"name": "createItem", "version": 1, "args": map[string]any{"item_id": item2, "project_id": "0193a5e0-0000-7000-8000-00000000f999", "title": "x"}}, 404, "project.not_found", ""},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := args(tt.mutation)
			if tt.reason != "mutation.id_conflict" {
				a["proposal_id"] = mutationID(0x200 + i)
			}
			rec := env.as(t, env.agent, "createProposal", a)
			assertProblem(t, rec, tt.status, tt.reason)
			var p Problem
			_ = json.Unmarshal(rec.Body.Bytes(), &p)
			if p.Detail != tt.detail {
				t.Fatalf("detail = %q, want %q", p.Detail, tt.detail)
			}
		})
	}
}

func TestCreateProposal_ProposedItemIsCreatedOnApproval(t *testing.T) {
	env := newProposalsEnv(t)
	res := decodeResult(t, env.as(t, env.agent, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "From the bot"}))
	if res.Status != "proposed" {
		t.Fatalf("result = %+v", res)
	}
	if p := env.proposal(t, res.ProposalID); p.ItemID != "" || p.ProjectID != newProject {
		t.Fatalf("proposal = %+v", p)
	}
	decodeResult(t, env.as(t, env.reviewer, "approveProposal", map[string]any{"proposal_id": res.ProposalID}))
	if it := env.item(t, item2).Item; it.Title != "From the bot" || it.CreatedByActorID != testAgentID {
		t.Fatalf("item = %+v", it)
	}
}

func TestRejectProposal(t *testing.T) {
	env := newProposalsEnv(t)
	res := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}))

	assertProblem(t, env.as(t, env.agent, "rejectProposal", map[string]any{"proposal_id": res.ProposalID}), 403, "permission.denied")
	decodeResult(t, env.as(t, env.reviewer, "rejectProposal", map[string]any{"proposal_id": res.ProposalID, "reason_md": "Not yet"}))
	if p := env.proposal(t, res.ProposalID); p.Status != "rejected" || p.ReviewedBy != reviewerID || p.ReviewNoteMD == nil || *p.ReviewNoteMD != "Not yet" {
		t.Fatalf("proposal = %+v", p)
	}
	ev := env.lastEvent(t, "proposal.rejected")
	if ev.ActorID != reviewerID || ev.Subject.ID != res.ProposalID {
		t.Fatalf("proposal.rejected = %+v", ev)
	}
	if got := env.item(t, item1).Item.StatusID; got == env.statuses["done"] {
		t.Fatal("a rejected proposal changed the item")
	}
	assertProblem(t, env.as(t, env.reviewer, "approveProposal", map[string]any{"proposal_id": res.ProposalID}), 422, "proposal.not_open")
}

func TestReopenProposal(t *testing.T) {
	env := newProposalsEnv(t)
	res := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}))
	reopen := map[string]any{"proposal_id": res.ProposalID}

	assertProblem(t, env.as(t, env.reviewer, "reopenProposal", reopen), 422, "proposal.not_rejected")
	decodeResult(t, env.as(t, env.reviewer, "rejectProposal", map[string]any{"proposal_id": res.ProposalID, "reason_md": "Not yet"}))

	// Only the person who rejected it, and only a human.
	assertProblem(t, env.as(t, env.agent, "reopenProposal", reopen), 403, "permission.denied")
	other := env.issue(t, testHumanID, "", "items:read", "items:write")
	assertProblem(t, env.as(t, other, "reopenProposal", reopen), 403, "proposal.not_reviewer")

	if r := decodeResult(t, env.as(t, env.reviewer, "reopenProposal", reopen)); r.Status != "applied" {
		t.Fatalf("result = %+v", r)
	}
	if p := env.proposal(t, res.ProposalID); p.Status != "open" || p.ReviewedBy != "" || p.ReviewedAt != nil || p.ReviewNoteMD != nil {
		t.Fatalf("proposal = %+v", p)
	}
	ev := env.lastEvent(t, "proposal.reopened")
	var payload struct {
		By string `json:"reopened_by_actor_id"`
	}
	_ = json.Unmarshal(ev.Payload, &payload)
	if ev.ActorID != reviewerID || ev.Subject.ID != res.ProposalID || payload.By != reviewerID {
		t.Fatalf("proposal.reopened = %+v %s", ev, ev.Payload)
	}

	// It is reviewed again like any open proposal.
	decodeResult(t, env.as(t, env.reviewer, "approveProposal", reopen))
	if got := env.item(t, item1).Item.StatusID; got != env.statuses["done"] {
		t.Fatalf("status = %s, want done", got)
	}
	assertProblem(t, env.as(t, env.reviewer, "reopenProposal", reopen), 422, "proposal.not_rejected")
}

func TestReopenProposal_NotWhenANewerVersionIsOpen(t *testing.T) {
	env := newProposalsEnv(t)
	first := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}))
	decodeResult(t, env.as(t, env.reviewer, "rejectProposal", map[string]any{"proposal_id": first.ProposalID}))
	second := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["todo"]}))
	if second.Status != "proposed" {
		t.Fatalf("second = %+v", second)
	}
	assertProblem(t, env.as(t, env.reviewer, "reopenProposal", map[string]any{"proposal_id": first.ProposalID}), 422, "proposal.replaced")

	// Once the newer one is decided, the older one can come back.
	decodeResult(t, env.as(t, env.reviewer, "rejectProposal", map[string]any{"proposal_id": second.ProposalID}))
	decodeResult(t, env.as(t, env.reviewer, "reopenProposal", map[string]any{"proposal_id": first.ProposalID}))
	if p := env.proposal(t, first.ProposalID); p.Status != "open" {
		t.Fatalf("first = %+v, want open", p)
	}
}

func TestApproveProposal_ConflictMarksTheProposal(t *testing.T) {
	env := newProposalsEnv(t)
	res := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}, 1))
	// Someone else changes the status after the agent looked.
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["todo"]}))

	approved := decodeResult(t, env.as(t, env.reviewer, "approveProposal", map[string]any{"proposal_id": res.ProposalID}))
	if approved.Status != "conflict" || len(approved.Current) == 0 {
		t.Fatalf("approve = %+v", approved)
	}
	if got := env.item(t, item1).Item.StatusID; got != env.statuses["todo"] {
		t.Fatalf("status = %s, want todo", got)
	}
	if p := env.proposal(t, res.ProposalID); p.Status != "conflict" || p.ReviewedBy != "" {
		t.Fatalf("proposal = %+v", p)
	}
	ev := env.lastEvent(t, "proposal.conflict")
	if ev.Seq != approved.Seq || ev.Mutation == nil || ev.Mutation.Name != "approveProposal" {
		t.Fatalf("proposal.conflict = %+v (seq %d)", ev, approved.Seq)
	}
	events, _ := env.db.EventsAfter(context.Background(), 0, 1000)
	for _, e := range events {
		if e.Type == "proposal.approved" {
			t.Fatal("a conflicting approval recorded proposal.approved")
		}
	}
}

func TestProposal_ConfidentialItemsStayHidden(t *testing.T) {
	env := newProposalsEnv(t, "items:read", "items:write", "confidential:read")
	env.setAutonomy(t, "propose")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "secret", "confidential": true}))
	decodeResult(t, env.send(t, "assign", map[string]any{"item_id": item2, "assignee_actor_id": testAgentID}))

	// The agent can see the item through its assignment, so it can propose.
	res := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item2, "status_id": env.statuses["done"]}))
	// A reviewer without access to the item can't find the proposal.
	for _, name := range []string{"approveProposal", "rejectProposal"} {
		assertProblem(t, env.as(t, env.reviewer, name, map[string]any{"proposal_id": res.ProposalID}), 404, "proposal.not_found")
	}
	if _, err := env.db.GetProposal(context.Background(), store.Viewer{ActorID: reviewerID, Role: "member", AllScopes: true, Now: env.clock.Now()}, res.ProposalID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetProposal by the reviewer = %v, want ErrNotFound", err)
	}
	// An admin who may read confidential items can review it.
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "admin"}
	assertProblem(t, env.as(t, env.reviewer, "approveProposal", map[string]any{"proposal_id": res.ProposalID}), 404, "proposal.not_found")
	admin := env.issue(t, reviewerID, "", "items:write", "confidential:read")
	decodeResult(t, env.as(t, admin, "approveProposal", map[string]any{"proposal_id": res.ProposalID}))
}

func TestApproveProposal_ChecksTheProposerAgain(t *testing.T) {
	env := newProposalsEnv(t)
	res := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}))
	if res.Status != "proposed" {
		t.Fatalf("result = %+v", res)
	}

	// The agent's owner takes away its write and propose scopes.
	ctx := context.Background()
	if err := env.db.InTx(ctx, func(tx *store.Tx) error {
		return tx.UpdateAgentRecord(ctx, store.AgentRecord{Agent: store.Agent{ActorID: testAgentID, OwnerActorID: testHumanID, AutonomyLevel: "propose", GrantedScopes: []string{"items:read"}}}, env.clock.Now())
	}); err != nil {
		t.Fatal(err)
	}
	assertProblem(t, env.as(t, env.reviewer, "approveProposal", map[string]any{"proposal_id": res.ProposalID}), 403, "proposal.proposer_not_allowed")
	if p := env.proposal(t, res.ProposalID); p.Status != "open" {
		t.Fatalf("proposal = %+v, want it still open", p)
	}
	if env.item(t, item1).Item.StatusID == env.statuses["done"] {
		t.Fatal("the refused approval changed the item")
	}
	if r := decodeResult(t, env.as(t, env.reviewer, "rejectProposal", map[string]any{"proposal_id": res.ProposalID})); r.Status != "applied" {
		t.Fatalf("reject = %+v", r)
	}
}

func TestProposal_NewerProposalSupersedesOlder(t *testing.T) {
	env := newProposalsEnv(t)
	setStatus := func(category string) map[string]any {
		return map[string]any{"item_id": item1, "status_id": env.statuses[category]}
	}

	first := decodeResult(t, env.as(t, env.agent, "setStatus", setStatus("todo")))
	title := decodeResult(t, env.as(t, env.agent, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"title": "y"}}))
	second := decodeResult(t, env.as(t, env.agent, "setStatus", setStatus("done")))
	if first.Status != "proposed" || title.Status != "proposed" || second.Status != "proposed" {
		t.Fatalf("results = %+v %+v %+v", first, title, second)
	}
	if p := env.proposal(t, first.ProposalID); p.Status != "superseded" {
		t.Fatalf("first = %+v, want superseded", p)
	}
	ev := env.lastEvent(t, "proposal.superseded")
	var payload struct {
		By string `json:"superseded_by_proposal_id"`
	}
	_ = json.Unmarshal(ev.Payload, &payload)
	created := env.lastEvent(t, "proposal.created")
	if ev.Subject.ID != first.ProposalID || payload.By != second.ProposalID || ev.Seq <= created.Seq || created.Subject.ID != second.ProposalID {
		t.Fatalf("proposal.superseded = %+v %s, proposal.created = %+v", ev, ev.Payload, created)
	}

	// A change to another field, or another field set, stays open.
	decodeResult(t, env.as(t, env.agent, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"priority": 1}}))
	if p := env.proposal(t, title.ProposalID); p.Status != "open" {
		t.Fatalf("title proposal = %+v, want open", p)
	}
	// Someone else's proposal doesn't supersede the agent's.
	propose := env.issue(t, reviewerID, "", "items:read", "items:propose")
	decodeResult(t, env.as(t, propose, "createProposal", map[string]any{"proposal_id": proposal1, "mutation": map[string]any{"name": "setStatus", "version": 1, "args": setStatus("todo")}}))
	if p := env.proposal(t, second.ProposalID); p.Status != "open" {
		t.Fatalf("second = %+v, want open", p)
	}

	assertProblem(t, env.as(t, env.reviewer, "approveProposal", map[string]any{"proposal_id": first.ProposalID}), 422, "proposal.not_open")
}
