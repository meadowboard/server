package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

type resolutionView struct {
	ResolvedAt        *time.Time `json:"resolved_at"`
	ResolvedByActorID *string    `json:"resolved_by_actor_id"`
}

func (e *itemsEnv) resolution(t *testing.T, commentID string) resolutionView {
	t.Helper()
	rec := e.get("/v1/items/"+item1+"/comments", "Bearer "+e.token)
	var out struct {
		Comments []struct {
			ID string `json:"id"`
			resolutionView
		} `json:"comments"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("GET comments = %d %s", rec.Code, rec.Body)
	}
	for _, c := range out.Comments {
		if c.ID == commentID {
			return c.resolutionView
		}
	}
	t.Fatalf("comment %s not listed", commentID)
	return resolutionView{}
}

func TestComments_ResolveAndUnresolve(t *testing.T) {
	env := newItemsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:write", "items:write", "items:read", "comments:write", "comments:read")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x"}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": comment1, "item_id": item1, "body_md": "Which colour?"}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": comment2, "item_id": item1, "parent_comment_id": comment1, "body_md": "Green."}))
	if r := env.resolution(t, comment1); r.ResolvedAt != nil || r.ResolvedByActorID != nil {
		t.Fatalf("new comment = %+v", r)
	}

	// Anyone who may comment resolves a thread, not only its author.
	env.colleague(t)
	grace := env.issue(t, reviewerID, "", "items:read", "comments:write", "comments:read")
	env.clock.Advance(time.Minute)
	env.n++
	res := decodeResult(t, env.mutate(t, grace, map[string]any{"client_mutation_id": mutationID(env.n), "name": "resolveComment", "version": 1,
		"args": map[string]any{"comment_id": comment1}}))
	ev := env.lastEvent(t, "comment.resolved")
	var payload struct {
		ItemID            string    `json:"item_id"`
		ResolvedAt        time.Time `json:"resolved_at"`
		ResolvedByActorID string    `json:"resolved_by_actor_id"`
	}
	if err := json.Unmarshal(ev.Payload, &payload); err != nil || ev.Seq != res.Seq || ev.Subject.ID != comment1 || ev.Subject.ProjectID != newProject ||
		payload.ItemID != item1 || payload.ResolvedByActorID != reviewerID || !payload.ResolvedAt.Equal(env.clock.Now()) {
		t.Fatalf("comment.resolved = %+v %s", ev, ev.Payload)
	}
	r := env.resolution(t, comment1)
	if r.ResolvedAt == nil || !r.ResolvedAt.Equal(env.clock.Now()) || r.ResolvedByActorID == nil || *r.ResolvedByActorID != reviewerID {
		t.Fatalf("resolved = %+v", r)
	}

	// Resolving again changes nothing and keeps who resolved it first.
	if again := decodeResult(t, env.send(t, "resolveComment", map[string]any{"comment_id": comment1})); again.Seq != res.Seq {
		t.Fatalf("repeat = %+v", again)
	}
	if r := env.resolution(t, comment1); *r.ResolvedByActorID != reviewerID {
		t.Fatalf("after repeat = %+v", r)
	}
	// A reply is part of its thread.
	assertProblem(t, env.send(t, "resolveComment", map[string]any{"comment_id": comment2}), 422, "comment.not_top_level")
	assertProblem(t, env.send(t, "unresolveComment", map[string]any{"comment_id": comment2}), 422, "comment.not_top_level")

	res = decodeResult(t, env.send(t, "unresolveComment", map[string]any{"comment_id": comment1}))
	if ev := env.lastEvent(t, "comment.unresolved"); ev.Seq != res.Seq || string(ev.Payload) == "" {
		t.Fatalf("comment.unresolved = %+v", ev)
	}
	if r := env.resolution(t, comment1); r.ResolvedAt != nil || r.ResolvedByActorID != nil {
		t.Fatalf("unresolved = %+v", r)
	}
	if again := decodeResult(t, env.send(t, "unresolveComment", map[string]any{"comment_id": comment1})); again.Seq != res.Seq {
		t.Fatalf("repeat unresolve = %+v", again)
	}
	assertProblem(t, env.send(t, "resolveComment", map[string]any{"comment_id": comment3}), 404, "comment.not_found")
}

func TestComments_ResolveHiddenCommentIsNotFound(t *testing.T) {
	env := newItemsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:write", "items:write", "items:read", "comments:write", "comments:read", "confidential:read")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "secret", "confidential": true}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": comment1, "item_id": item1, "body_md": "Hush"}))

	env.colleague(t)
	noConfidential := env.issue(t, reviewerID, "", "items:read", "comments:write", "comments:read")
	env.n++
	rec := env.mutate(t, noConfidential, map[string]any{"client_mutation_id": mutationID(env.n), "name": "resolveComment", "version": 1,
		"args": map[string]any{"comment_id": comment1}})
	assertProblem(t, rec, 404, "comment.not_found")
}
