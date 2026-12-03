package api

import (
	"net/http"
	"testing"
	"time"
)

func TestAgentStats_CountsWhatTheCallerMaySee(t *testing.T) {
	env := newProposalsEnv(t, "items:read", "items:write", "confidential:read")
	done := env.statuses["done"]
	since := env.clock.Now().Format(time.RFC3339)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "two"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item3, "project_id": newProject, "title": "secret", "confidential": true}))

	approved := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": done}))
	rejected := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item2, "status_id": done}))
	decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item3, "status_id": done})) // stays open
	env.clock.Advance(time.Hour)
	env.reviewer = env.issue(t, reviewerID, "", "items:read", "items:write")
	decodeResult(t, env.as(t, env.reviewer, "approveProposal", map[string]any{"proposal_id": approved.ProposalID}))
	env.clock.Advance(2 * time.Hour)
	env.reviewer = env.issue(t, reviewerID, "", "items:read", "items:write")
	decodeResult(t, env.as(t, env.reviewer, "rejectProposal", map[string]any{"proposal_id": rejected.ProposalID}))
	env.setAutonomy(t, "auto")
	env.agent = env.issue(t, testAgentID, testHumanID, "items:read", "items:write")
	if res := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item2, "status_id": done})); res.Status != "applied" {
		t.Fatalf("direct mutation = %+v", res)
	}
	env.clock.Advance(time.Second) // until is exclusive and defaults to now

	path := "/v1/agents/" + testAgentID + "/stats?since=" + since
	var all, limited agentStatsJSON
	if code := env.getJSON(t, path, env.issue(t, testHumanID, "", "members:read", "items:read", "confidential:read"), &all); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if p := all.Proposals; p.Open != 1 || p.Approved != 1 || p.Rejected != 1 || p.Conflict != 0 || p.Superseded != 0 {
		t.Fatalf("proposals = %+v", p)
	}
	if all.ApprovalRate == nil || *all.ApprovalRate != 0.5 {
		t.Fatalf("approval_rate = %v", all.ApprovalRate)
	}
	// Reviewed after one and three hours.
	if all.MedianReviewSeconds == nil || *all.MedianReviewSeconds != 2*3600 {
		t.Fatalf("median_review_seconds = %v", all.MedianReviewSeconds)
	}
	if all.MutationsApplied != 1 {
		t.Fatalf("mutations_applied = %d", all.MutationsApplied)
	}

	if code := env.getJSON(t, path, env.issue(t, testHumanID, "", "members:read", "items:read"), &limited); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if limited.Proposals.Open != 0 || limited.Proposals.Approved != 1 {
		t.Fatalf("without confidential:read, proposals = %+v", limited.Proposals)
	}

	// Nothing in an earlier window.
	var empty agentStatsJSON
	earlier := "/v1/agents/" + testAgentID + "/stats?until=" + since
	if code := env.getJSON(t, earlier, env.issue(t, testHumanID, "", "members:read", "items:read"), &empty); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if empty.ApprovalRate != nil || empty.MedianReviewSeconds != nil || empty.Proposals.Approved != 0 || empty.MutationsApplied != 0 {
		t.Fatalf("earlier window = %+v", empty)
	}
}

func TestAgentStats_Errors(t *testing.T) {
	env := newProposalsEnv(t)
	token := env.issue(t, testHumanID, "", "members:read")
	assertProblem(t, env.get("/v1/agents/"+testAgentID+"/stats", "Bearer "+env.issue(t, testHumanID, "", "items:read")), 403, "permission.scope_missing")
	assertProblem(t, env.get("/v1/agents/"+reviewerID+"/stats", "Bearer "+token), 404, "agent.not_found")
	assertProblem(t, env.get("/v1/agents/"+testAgentID+"/stats?since=yesterday", "Bearer "+token), 400, "problem.bad_request")
	assertProblem(t, env.get("/v1/agents/"+testAgentID+"/stats?since=2027-02-01T00:00:00Z&until=2027-01-01T00:00:00Z", "Bearer "+token), 400, "problem.bad_request")
}
