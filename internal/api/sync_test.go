package api

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
)

const (
	item4        = "0193a5e0-0000-7000-8000-00000000f104"
	item5        = "0193a5e0-0000-7000-8000-00000000f105"
	privateProj  = "0193a5e0-0000-7000-8000-00000000f0a1"
	syncComment1 = "0193a5e0-0000-7000-8000-00000000f5a1"
	syncComment2 = "0193a5e0-0000-7000-8000-00000000f5a2"
)

type eventListResponse struct {
	Events []struct {
		Seq     int64  `json:"seq"`
		Type    string `json:"type"`
		Subject struct {
			Kind      string `json:"kind"`
			ID        string `json:"id"`
			ProjectID string `json:"project_id"`
			ItemID    string `json:"item_id"`
		} `json:"subject"`
	} `json:"events"`
	NextAfter int64 `json:"next_after"`
}

// feed reads the whole pull feed for a token, limit events at a time, and
// returns "type subject-id" for every event.
func (e *testEnv) feed(t *testing.T, token string, limit int) ([]string, int64) {
	t.Helper()
	var got []string
	var after int64
	for range 100 {
		var page eventListResponse
		if code := e.getJSON(t, fmt.Sprintf("/v1/sync/events?after=%d&limit=%d", after, limit), token, &page); code != http.StatusOK {
			t.Fatalf("status = %d", code)
		}
		for _, ev := range page.Events {
			if ev.Seq <= after {
				t.Fatalf("seq %d not after %d", ev.Seq, after)
			}
			after = ev.Seq
			got = append(got, ev.Type+" "+ev.Subject.ID)
		}
		if page.NextAfter < after {
			t.Fatalf("next_after %d went back from %d", page.NextAfter, after)
		}
		if len(page.Events) == 0 && page.NextAfter == after {
			return got, after
		}
		after = page.NextAfter
	}
	t.Fatal("feed did not end")
	return nil, 0
}

// TestSyncEvents_NeverLeaksWhatTheRecipientMayNotSee proves that the pull
// feed filters confidential items, their comments and links, private
// projects, deleted confidential items and admin-only events.
func TestSyncEvents_NeverLeaksWhatTheRecipientMayNotSee(t *testing.T) {
	env := newProposalsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:write", "projects:read", "items:write", "items:read", "comments:write", "comments:read", "confidential:read", "members:read")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "secret", "confidential": true}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": syncComment1, "item_id": item2, "body_md": "secret comment"}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": syncComment2, "item_id": item1, "body_md": "open comment"}))
	decodeResult(t, env.send(t, "linkItems", map[string]any{"from_item_id": item1, "to_item_id": item2, "kind": "blocks"}))
	decodeResult(t, env.send(t, "createProject", map[string]any{"project_id": privateProj, "key": "SEC", "name": "Secret", "visibility": "private"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item3, "project_id": newProject, "title": "gone secret", "confidential": true}))
	decodeResult(t, env.send(t, "deleteItem", map[string]any{"item_id": item3}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item4, "project_id": newProject, "title": "gone open"}))
	decodeResult(t, env.send(t, "deleteItem", map[string]any{"item_id": item4}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item5, "project_id": newProject, "title": "secret later"}))
	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item5, "confidential": true, "embargo_until": nil}))
	decodeResult(t, env.send(t, "deleteItem", map[string]any{"item_id": item5}))

	reviewer := env.issue(t, reviewerID, "", "projects:read", "items:read", "comments:read", "members:read")
	seen, head := env.feed(t, reviewer, 2)
	for _, hidden := range []string{
		"item.created " + item2, "comment.created " + syncComment1, "item.link_added " + item1,
		"project.created " + privateProj, "item.created " + item3, "item.deleted " + item3, "item.deleted " + item5,
		"token.issued " + testAgentID,
	} {
		if slices.Contains(seen, hidden) {
			t.Errorf("reviewer received %s", hidden)
		}
	}
	for _, visible := range []string{
		"project.created " + newProject, "item.created " + item1, "comment.created " + syncComment2, "item.deleted " + item4,
	} {
		if !slices.Contains(seen, visible) {
			t.Errorf("reviewer did not receive %s", visible)
		}
	}
	// Whole pages and single events agree, and the cursor ends at the head.
	if again, _ := env.feed(t, reviewer, 1000); !slices.Equal(again, seen) {
		t.Errorf("paging changed the feed:\n%v\n%v", seen, again)
	}
	if all, allHead := env.feed(t, env.token, 1000); allHead != head || !slices.Contains(all, "item.created "+item2) || !slices.Contains(all, "comment.created "+syncComment1) {
		t.Errorf("creator with confidential:read misses events: %v", all)
	}

	// Without comments:read there are no comment events; without items:read no item events.
	onlyProjects := env.issue(t, reviewerID, "", "projects:read")
	got, _ := env.feed(t, onlyProjects, 1000)
	for _, ev := range got {
		if ev != "project.created "+newProject && !slices.Contains([]string{"status", "label", "cycle"}, ev[:6]) {
			t.Errorf("projects:read only received %s", ev)
		}
	}
}

func TestSyncEvents_BadParameters(t *testing.T) {
	env := newTestEnv(t)
	token := env.issue(t, testHumanID, "", "items:read")
	for _, q := range []string{"", "after=x", "after=-1", "after=0&limit=0", "after=0&limit=1001"} {
		var out eventListResponse
		if code := env.getJSON(t, "/v1/sync/events?"+q, token, &out); code != http.StatusBadRequest {
			t.Errorf("%q = %d", q, code)
		}
	}
}

type idJSON struct {
	ID string `json:"id"`
}

type snapshotResponse struct {
	Seq       int64    `json:"seq"`
	Projects  []idJSON `json:"projects"`
	Statuses  []idJSON `json:"statuses"`
	Items     []idJSON `json:"items"`
	ItemLinks []struct {
		FromItemID string `json:"from_item_id"`
	} `json:"item_links"`
	Comments []idJSON `json:"comments"`
	Actors   []struct {
		ID   string `json:"id"`
		Kind string `json:"kind"`
	} `json:"actors"`
}

func ids(list []idJSON) []string {
	out := []string{}
	for _, v := range list {
		out = append(out, v.ID)
	}
	return out
}

func TestSyncSnapshot_OnlyWhatTheCallerMaySee(t *testing.T) {
	env := newProposalsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:write", "projects:read", "items:write", "items:read", "comments:write", "comments:read", "confidential:read")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "secret", "confidential": true}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": syncComment1, "item_id": item2, "body_md": "secret comment"}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": syncComment2, "item_id": item1, "body_md": "open comment"}))
	decodeResult(t, env.send(t, "linkItems", map[string]any{"from_item_id": item1, "to_item_id": item2, "kind": "blocks"}))
	decodeResult(t, env.send(t, "createProject", map[string]any{"project_id": privateProj, "key": "SEC", "name": "Secret", "visibility": "private"}))
	path := "/v1/sync/snapshot?scope=" + newProject + "," + privateProj

	reviewer := env.issue(t, reviewerID, "", "projects:read", "items:read", "comments:read")
	var s snapshotResponse
	if code := env.getJSON(t, path, reviewer, &s); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	projectIDs := ids(s.Projects)
	itemIDs := ids(s.Items)
	commentIDs := ids(s.Comments)
	if !slices.Equal(projectIDs, []string{newProject}) || !slices.Equal(itemIDs, []string{item1}) || len(s.ItemLinks) != 0 ||
		!slices.Equal(commentIDs, []string{syncComment2}) || len(s.Statuses) == 0 {
		t.Fatalf("reviewer snapshot = %+v", s)
	}
	if len(s.Actors) != 1 || s.Actors[0].ID != testHumanID || s.Actors[0].Kind != "human" {
		t.Fatalf("actors = %+v", s.Actors)
	}
	// The snapshot's seq is the head of the log, where the feed continues.
	if _, head := env.feed(t, reviewer, 1000); s.Seq != head {
		t.Fatalf("seq = %d, head = %d", s.Seq, head)
	}

	var all snapshotResponse
	env.getJSON(t, path, env.token, &all)
	if len(all.Projects) != 2 || len(all.Items) != 2 || len(all.ItemLinks) != 1 || len(all.Comments) != 2 {
		t.Fatalf("creator snapshot = %+v", all)
	}

	// Without comments:read there are no comments; without items:read no items.
	var noComments snapshotResponse
	env.getJSON(t, path, env.issue(t, reviewerID, "", "items:read"), &noComments)
	if len(noComments.Items) != 1 || len(noComments.Comments) != 0 {
		t.Fatalf("items:read only = %+v", noComments)
	}
	var projectsOnly snapshotResponse
	env.getJSON(t, path, env.issue(t, reviewerID, "", "projects:read"), &projectsOnly)
	if len(projectsOnly.Projects) != 1 || len(projectsOnly.Items) != 0 {
		t.Fatalf("projects:read only = %+v", projectsOnly)
	}

	for _, q := range []string{"", "?scope=x", "?scope="} {
		if code := env.getJSON(t, "/v1/sync/snapshot"+q, reviewer, &s); code != http.StatusBadRequest {
			t.Errorf("%q = %d", q, code)
		}
	}
	assertProblem(t, env.get(path, "Bearer "+env.issue(t, reviewerID, "", "comments:read")), http.StatusForbidden, "permission.scope_missing")
}
