package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/meadowboard/server/internal/system"
)

func (e *proposalsEnv) nextItem(t *testing.T, token, body string) (id, reason string) {
	t.Helper()
	rec := e.postJSON(t, token, "/v1/projects/"+newProject+"/next-item", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("next-item = %d %s", rec.Code, rec.Body)
	}
	var got struct {
		Item *struct {
			ID        string  `json:"id"`
			ClaimedBy *string `json:"claimed_by_actor_id"`
		} `json:"item"`
		Reason *string `json:"reason"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Reason != nil {
		reason = *got.Reason
	}
	if got.Item != nil {
		id = got.Item.ID
		if got.Item.ClaimedBy == nil {
			t.Fatalf("returned item %s is not claimed", id)
		}
	}
	return id, reason
}

func TestNextItem(t *testing.T) {
	env := newProposalsEnv(t)
	env.withWorkflow(t)
	// The claims dispatch submits get fresh ids; the test's sequential
	// ids would be too old for the mutation log.
	env.api.opts.IDs = system.UUIDv7{}
	todo := env.statuses["todo"]
	// item1 sits in the default backlog status, so it is never handed out.
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "a", "status_id": todo}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item3, "project_id": newProject, "title": "b", "status_id": todo, "assignee_actor_id": testHumanID}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item4, "project_id": newProject, "title": "c", "status_id": todo, "label_ids": []string{labelBug}}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item5, "project_id": newProject, "title": "d", "status_id": todo}))

	// A label filter picks only matching items.
	if id, reason := env.nextItem(t, env.agent, `{"label_ids":["`+labelBug+`"]}`); id != item4 || reason != "" {
		t.Fatalf("labelled = %q %q", id, reason)
	}
	// Rank order, skipping the item assigned to someone else.
	if id, _ := env.nextItem(t, env.agent, ``); id != item2 {
		t.Fatalf("first = %q", id)
	}
	// The person's claim on item5 keeps it from the agent, which gets its
	// own claimed item back, as after a restart.
	decodeResult(t, env.as(t, env.reviewer, "claimItem", map[string]any{"item_id": item5}))
	if id, _ := env.nextItem(t, env.agent, `{"lease_minutes": 60}`); id != item2 {
		t.Fatalf("resumed = %q", id)
	}
	// The assignee gets their own item.
	if id, _ := env.nextItem(t, env.token, `{}`); id != item3 {
		t.Fatalf("assignee = %q", id)
	}
	if id, reason := env.nextItem(t, env.reviewer, `{"label_ids":["`+labelBug+`"]}`); id != "" || reason != "empty" {
		t.Fatalf("all taken = %q %q", id, reason)
	}

	// A review status at its limit stops dispatch.
	decodeResult(t, env.send(t, "createStatus", map[string]any{"status_id": statusReview, "project_id": newProject, "name": "In review", "category": "review", "wip_limit": 1}))
	decodeResult(t, env.send(t, "releaseClaim", map[string]any{"item_id": item5}))
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item2, "status_id": statusReview}))
	if id, reason := env.nextItem(t, env.agent, ``); id != "" || reason != "review_full" {
		t.Fatalf("review full = %q %q", id, reason)
	}
	decodeResult(t, env.send(t, "updateStatus", map[string]any{"status_id": statusReview, "fields": map[string]any{"wip_limit": 2}}))
	if id, _ := env.nextItem(t, env.agent, ``); id != item4 {
		t.Fatalf("after raising the limit = %q", id)
	}

	assertProblem(t, env.postJSON(t, env.agent, "/v1/projects/0193a5e0-0000-7000-8000-00000000f0ff/next-item", ``), 404, "project.not_found")
	readOnly := env.issue(t, testAgentID, testHumanID, "items:read")
	if rec := env.postJSON(t, readOnly, "/v1/projects/"+newProject+"/next-item", ``); rec.Code != http.StatusForbidden {
		t.Fatalf("read-only = %d", rec.Code)
	}
}
