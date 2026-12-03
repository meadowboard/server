package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

type timelineResponse struct {
	Events []struct {
		Seq        int64  `json:"seq"`
		Type       string `json:"type"`
		Actor      struct{ ID, Kind string }
		OnBehalfOf *struct{ ID, Kind string } `json:"on_behalf_of"`
		Subject    struct{ Kind, ID string }
		Mutation   *struct {
			Name string `json:"name"`
		} `json:"mutation"`
	} `json:"events"`
	NextCursor *string `json:"next_cursor"`
}

func (e *testEnv) getJSON(t *testing.T, path, token string, out any) int {
	t.Helper()
	rec := e.get(path, "Bearer "+token)
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
	}
	return rec.Code
}

func TestItemTimeline_NewestFirstWithChildrenAndLinks(t *testing.T) {
	env := newItemsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:write", "projects:read", "items:write", "items:read", "comments:write", "comments:read", "confidential:read")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "one"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "secret", "confidential": true}))
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"title": "One"}}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": comment1, "item_id": item1, "body_md": "hi"}))
	decodeResult(t, env.send(t, "deleteComment", map[string]any{"comment_id": comment1}))
	decodeResult(t, env.send(t, "linkItems", map[string]any{"from_item_id": item2, "to_item_id": item1, "kind": "blocks"}))

	var tl timelineResponse
	if code := env.getJSON(t, "/v1/items/"+item1+"/events", env.token, &tl); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	var types []string
	for _, e := range tl.Events {
		types = append(types, e.Type)
	}
	want := []string{"item.link_added", "comment.deleted", "comment.created", "item.updated", "item.created"}
	if len(types) != len(want) {
		t.Fatalf("types = %v, want %v", types, want)
	}
	for i := range want {
		if types[i] != want[i] {
			t.Fatalf("types = %v, want %v", types, want)
		}
	}
	if e := tl.Events[4]; e.Actor.ID != testHumanID || e.Actor.Kind != "human" || e.OnBehalfOf != nil || e.Mutation == nil || e.Mutation.Name != "createItem" {
		t.Fatalf("item.created = %+v", e)
	}

	// Paging, newest first.
	var page timelineResponse
	env.getJSON(t, "/v1/items/"+item1+"/events?limit=2", env.token, &page)
	if len(page.Events) != 2 || page.NextCursor == nil {
		t.Fatalf("page = %+v", page)
	}
	var rest timelineResponse
	env.getJSON(t, "/v1/items/"+item1+"/events?limit=5&cursor="+*page.NextCursor, env.token, &rest)
	if len(rest.Events) != 3 || rest.Events[0].Seq >= page.Events[1].Seq || rest.NextCursor != nil {
		t.Fatalf("rest = %+v", rest)
	}

	// A link from an item the viewer can't see stays hidden.
	open := env.issue(t, testHumanID, "", "items:read", "comments:read")
	var hidden timelineResponse
	env.getJSON(t, "/v1/items/"+item1+"/events", open, &hidden)
	if len(hidden.Events) != 4 || hidden.Events[0].Type != "comment.deleted" {
		t.Fatalf("without confidential:read = %+v", hidden)
	}

	// Comment events need comments:read, as in the event feed.
	var noComments timelineResponse
	env.getJSON(t, "/v1/items/"+item1+"/events", env.issue(t, testHumanID, "", "items:read"), &noComments)
	if len(noComments.Events) != 2 || noComments.Events[0].Type != "item.updated" {
		t.Fatalf("without comments:read = %+v", noComments)
	}
	if code := env.getJSON(t, "/v1/items/"+item2+"/events", open, &hidden); code != http.StatusNotFound {
		t.Fatalf("hidden item timeline = %d", code)
	}
	if code := env.getJSON(t, "/v1/items/"+item1+"/events?cursor=x", env.token, &hidden); code != http.StatusBadRequest {
		t.Fatalf("bad cursor = %d", code)
	}
}

type proposalListResponse struct {
	Proposals []struct {
		ID     string  `json:"id"`
		ItemID *string `json:"item_id"`
		Status string  `json:"status"`
	} `json:"proposals"`
	NextCursor *string `json:"next_cursor"`
}

func TestListProposals_FiltersAndVisibility(t *testing.T) {
	env := newProposalsEnv(t, "items:read", "items:write", "confidential:read")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "secret", "confidential": true}))
	first := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}, 1))
	env.clock.Advance(time.Second)
	second := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item2, "status_id": env.statuses["done"]}, 1))
	decodeResult(t, env.as(t, env.reviewer, "rejectProposal", map[string]any{"proposal_id": first.ProposalID}))

	var all proposalListResponse
	env.getJSON(t, "/v1/proposals", env.token, &all)
	if len(all.Proposals) != 2 || all.Proposals[0].ID != second.ProposalID || all.Proposals[1].Status != "rejected" {
		t.Fatalf("all = %+v", all)
	}
	var open proposalListResponse
	env.getJSON(t, "/v1/proposals?status=open", env.token, &open)
	if len(open.Proposals) != 1 || open.Proposals[0].ID != second.ProposalID {
		t.Fatalf("open = %+v", open)
	}
	var byItem proposalListResponse
	env.getJSON(t, "/v1/proposals?item="+item1, env.token, &byItem)
	if len(byItem.Proposals) != 1 || byItem.Proposals[0].ID != first.ProposalID {
		t.Fatalf("by item = %+v", byItem)
	}
	var byProposer proposalListResponse
	env.getJSON(t, "/v1/proposals?proposer="+testAgentID, env.token, &byProposer)
	if len(byProposer.Proposals) != 2 {
		t.Fatalf("by proposer = %+v", byProposer)
	}
	env.getJSON(t, "/v1/proposals?proposer="+reviewerID, env.token, &byProposer)
	if len(byProposer.Proposals) != 0 {
		t.Fatalf("by another proposer = %+v", byProposer)
	}
	var page proposalListResponse
	env.getJSON(t, "/v1/proposals?limit=1", env.token, &page)
	if page.NextCursor == nil {
		t.Fatal("no next cursor")
	}
	env.getJSON(t, "/v1/proposals?limit=1&cursor="+*page.NextCursor, env.token, &page)
	if len(page.Proposals) != 1 || page.Proposals[0].ID != first.ProposalID || page.NextCursor != nil {
		t.Fatalf("second page = %+v", page)
	}

	// The proposal about a confidential item is hidden without access.
	var visible proposalListResponse
	env.getJSON(t, "/v1/proposals", env.reviewer, &visible)
	if len(visible.Proposals) != 1 || visible.Proposals[0].ID != first.ProposalID {
		t.Fatalf("reviewer sees %+v", visible)
	}
	if code := env.getJSON(t, "/v1/proposals?status=pending", env.token, &visible); code != http.StatusBadRequest {
		t.Fatalf("bad status = %d", code)
	}
	if code := env.getJSON(t, "/v1/proposals?proposer=me", env.token, &visible); code != http.StatusBadRequest {
		t.Fatalf("bad proposer = %d", code)
	}

	// One proposal by id, with the same visibility.
	var one struct {
		Proposal struct {
			ID, Status string
		} `json:"proposal"`
	}
	if code := env.getJSON(t, "/v1/proposals/"+first.ProposalID, env.reviewer, &one); code != http.StatusOK || one.Proposal.ID != first.ProposalID || one.Proposal.Status != "rejected" {
		t.Fatalf("get first = %d %+v", code, one)
	}
	assertProblem(t, env.get("/v1/proposals/"+second.ProposalID, "Bearer "+env.reviewer), http.StatusNotFound, "proposal.not_found")
	assertProblem(t, env.get("/v1/proposals/0193a5e0-0000-7000-8000-00000000f999", "Bearer "+env.token), http.StatusNotFound, "proposal.not_found")
	assertProblem(t, env.get("/v1/proposals/not-a-uuid", "Bearer "+env.token), http.StatusNotFound, "proposal.not_found")
}

// A deleted item's history stays in the log, but no caller can read it
// through the timeline, not even an owner (specs/events.md, Retention).
func TestItemTimeline_DeletedItemIsGone(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "secret", "confidential": true}))
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"priority": 2}}))
	if rec := env.get("/v1/items/"+item1+"/events", "Bearer "+env.token); rec.Code != 200 {
		t.Fatalf("timeline before delete = %d", rec.Code)
	}
	decodeResult(t, env.send(t, "deleteItem", map[string]any{"item_id": item1}))
	assertProblem(t, env.get("/v1/items/"+item1+"/events", "Bearer "+env.token), 404, "item.not_found")
}

func TestItemTimeline_AccessEventsNeedExplicitAccess(t *testing.T) {
	env := newItemsEnv(t)
	grace := env.colleague(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "once secret", "confidential": true}))
	decodeResult(t, env.send(t, "grantItemAccess", map[string]any{"item_id": item1, "actor_id": reviewerID}))
	decodeResult(t, env.send(t, "revokeItemAccess", map[string]any{"item_id": item1, "actor_id": reviewerID}))
	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item1, "confidential": false, "embargo_until": nil}))

	var tl timelineResponse
	if code := env.getJSON(t, "/v1/items/"+item1+"/events", grace, &tl); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	for _, e := range tl.Events {
		if strings.HasPrefix(e.Type, "item.access_") {
			t.Fatalf("a viewer without explicit access got %s: %+v", e.Type, tl.Events)
		}
	}
	var own timelineResponse
	env.getJSON(t, "/v1/items/"+item1+"/events", env.token, &own)
	var access int
	for _, e := range own.Events {
		if strings.HasPrefix(e.Type, "item.access_") {
			access++
		}
	}
	if access != 2 {
		t.Fatalf("the creator got %d access events, want 2: %+v", access, own.Events)
	}
}
