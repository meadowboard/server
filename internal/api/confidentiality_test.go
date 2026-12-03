package api

import (
	"net/http"
	"testing"
	"time"
)

func TestSetConfidential_HidesTheItemFromViewersWithoutAccess(t *testing.T) {
	env := newProposalsEnv(t)
	reviewer := env.issue(t, reviewerID, "", "items:read", "items:write", "confidential:read")
	noScope := env.issue(t, testHumanID, "", "items:read")
	visible := func(token string) bool {
		t.Helper()
		return env.get("/v1/items/"+item1, "Bearer "+token).Code == http.StatusOK
	}

	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item1, "confidential": true, "embargo_until": nil}))
	ev := env.lastEvent(t, "item.confidentiality_changed")
	if ev.Subject.ID != item1 {
		t.Fatalf("event = %+v", ev)
	}
	if !visible(env.token) || visible(reviewer) || visible(noScope) {
		t.Fatalf("visible: creator %v, reviewer %v, creator without confidential:read %v", visible(env.token), visible(reviewer), visible(noScope))
	}
	if titles := env.titles(t, newProject); len(titles) != 1 {
		t.Fatalf("creator's list = %v", titles)
	}
	if titles, _ := env.listItemTitles(t, "/v1/projects/"+newProject+"/items", reviewer); len(titles) != 0 {
		t.Fatalf("reviewer's list = %v, want the item hidden", titles)
	}
	// A viewer who can't see it can't change it back.
	assertProblem(t, env.as(t, reviewer, "setConfidential", map[string]any{"item_id": item1, "confidential": false, "embargo_until": nil}), 404, "item.not_found")

	// Granting access makes it visible; revoking hides it again.
	decodeResult(t, env.send(t, "grantItemAccess", map[string]any{"item_id": item1, "actor_id": reviewerID}))
	env.lastEvent(t, "item.access_granted")
	if !visible(reviewer) {
		t.Fatal("granted reviewer can't see the item")
	}
	decodeResult(t, env.send(t, "revokeItemAccess", map[string]any{"item_id": item1, "actor_id": reviewerID}))
	env.lastEvent(t, "item.access_revoked")
	if visible(reviewer) {
		t.Fatal("revoked reviewer still sees the item")
	}

	// An embargo in the future hides it too; one in the past doesn't.
	future := env.clock.Now().Add(time.Hour).Format(time.RFC3339)
	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item1, "confidential": false, "embargo_until": future}))
	if visible(reviewer) {
		t.Fatal("embargoed item is visible")
	}
	past := env.clock.Now().Add(-time.Hour).Format(time.RFC3339)
	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item1, "confidential": false, "embargo_until": past}))
	if !visible(reviewer) {
		t.Fatal("item with a past embargo is hidden")
	}
}

func TestSetConfidential_NeedsExplicitAccess(t *testing.T) {
	env := newProposalsEnv(t)
	reviewer := env.issue(t, reviewerID, "", "items:read", "items:write", "confidential:read")
	args := map[string]any{"item_id": item1, "confidential": true, "embargo_until": nil}

	assertProblem(t, env.as(t, reviewer, "setConfidential", args), 403, "item.confidential_not_allowed")
	assertProblem(t, env.as(t, reviewer, "grantItemAccess", map[string]any{"item_id": item1, "actor_id": reviewerID}), 403, "item.confidential_not_allowed")
	assertProblem(t, env.send(t, "grantItemAccess", map[string]any{"item_id": item1, "actor_id": "0193a5e0-0000-7000-8000-00000000a0ff"}), 404, "actor.not_found")

	// Without base the change applies; based on a version from before
	// someone else's change it conflicts.
	decodeResult(t, env.send(t, "grantItemAccess", map[string]any{"item_id": item1, "actor_id": reviewerID}))
	decodeResult(t, env.as(t, reviewer, "setConfidential", args))
	res := decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item1, "confidential": false, "embargo_until": nil}, 1))
	if res.Status != "conflict" {
		t.Fatalf("result = %+v", res)
	}
	// Agents need autonomy auto, since these can't be proposed.
	agent := env.issue(t, testAgentID, testHumanID, "items:write", "confidential:read")
	assertProblem(t, env.as(t, agent, "grantItemAccess", map[string]any{"item_id": item1, "actor_id": reviewerID}), 403, "permission.denied")
}
