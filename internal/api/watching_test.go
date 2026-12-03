package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
)

const watchComment = "0193a5e0-0000-7000-8000-00000000f7a1"

// watching returns ItemDetail.watching for the token's actor, or nil
// when the answer leaves it out.
func (e *proposalsEnv) watching(t *testing.T, token, itemID string) *bool {
	t.Helper()
	var d struct {
		Watching *bool `json:"watching"`
	}
	rec := e.get("/v1/items/"+itemID, "Bearer "+token)
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("get item = %d %s", rec.Code, rec.Body)
	}
	return d.Watching
}

// timelineTypes returns the types of the item's events the token may see.
func (e *proposalsEnv) timelineTypes(t *testing.T, token, itemID string) []string {
	t.Helper()
	var tl struct {
		Events []struct {
			Type string `json:"type"`
		} `json:"events"`
	}
	rec := e.get("/v1/items/"+itemID+"/events", "Bearer "+token)
	if err := json.Unmarshal(rec.Body.Bytes(), &tl); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("timeline = %d %s", rec.Code, rec.Body)
	}
	var types []string
	for _, ev := range tl.Events {
		types = append(types, ev.Type)
	}
	return types
}

// newWatchEnv is newProposalsEnv with tokens that may also comment.
func newWatchEnv(t *testing.T) *proposalsEnv {
	t.Helper()
	env := newProposalsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:read", "items:read", "items:write", "comments:write", "confidential:read")
	env.reviewer = env.issue(t, reviewerID, "", "items:read", "items:write", "comments:write")
	return env
}

func mention(name, actorID string) string { return "[@" + name + "](mention:" + actorID + ")" }

func TestWatching_AutomaticRulesAndExplicitChoice(t *testing.T) {
	env := newWatchEnv(t)
	is := func(token string, want bool) {
		t.Helper()
		if got := env.watching(t, token, item1); got == nil || *got != want {
			t.Fatalf("watching = %v, want %v", got, want)
		}
	}
	// The creator watches; someone else doesn't.
	is(env.token, true)
	is(env.reviewer, false)
	// Agents get no watch state at all.
	if got := env.watching(t, env.agent, item1); got != nil {
		t.Fatalf("agent's watching = %v, want it left out", *got)
	}

	// Being mentioned in the body makes a person watch.
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"body_md": "Ask " + mention("Grace", reviewerID)}}))
	is(env.reviewer, true)

	// Unwatching is explicit, sticks after commenting again, and is told
	// only to the person.
	decodeResult(t, env.as(t, env.reviewer, "unwatchItem", map[string]any{"item_id": item1}))
	ev := env.lastEvent(t, "item.watch_changed")
	if ev.ActorID != reviewerID || string(ev.Payload) != `{"watching": false}` && string(ev.Payload) != `{"watching":false}` {
		t.Fatalf("event = %+v %s", ev, ev.Payload)
	}
	is(env.reviewer, false)
	decodeResult(t, env.as(t, env.reviewer, "addComment", map[string]any{"comment_id": watchComment, "item_id": item1, "body_md": "Noted"}))
	is(env.reviewer, false)
	if !slices.Contains(env.timelineTypes(t, env.reviewer, item1), "item.watch_changed") {
		t.Fatal("the person doesn't see their own item.watch_changed")
	}
	if slices.Contains(env.timelineTypes(t, env.token, item1), "item.watch_changed") {
		t.Fatal("someone else sees item.watch_changed")
	}

	// The same explicit choice again changes nothing and emits nothing.
	before := len(env.timelineTypes(t, env.reviewer, item1))
	res := decodeResult(t, env.as(t, env.reviewer, "unwatchItem", map[string]any{"item_id": item1}))
	if res.Status != "applied" || len(env.timelineTypes(t, env.reviewer, item1)) != before {
		t.Fatalf("repeated unwatch = %+v", res)
	}
	decodeResult(t, env.as(t, env.reviewer, "watchItem", map[string]any{"item_id": item1}))
	is(env.reviewer, true)

	// Only humans watch.
	assertProblem(t, env.as(t, env.agent, "watchItem", map[string]any{"item_id": item1}), 403, "permission.denied")
	assertProblem(t, env.as(t, env.reviewer, "watchItem", map[string]any{"item_id": item2}), 404, "item.not_found")
}

func TestWatching_CommentingAndAssignmentWatch(t *testing.T) {
	env := newWatchEnv(t)
	decodeResult(t, env.as(t, env.reviewer, "addComment", map[string]any{"comment_id": watchComment, "item_id": item1, "body_md": "Hi"}))
	if got := env.watching(t, env.reviewer, item1); got == nil || !*got {
		t.Fatal("a commenter doesn't watch")
	}
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "y", "assignee_actor_id": reviewerID}))
	if got := env.watching(t, env.reviewer, item2); got == nil || !*got {
		t.Fatal("the assignee of a new item doesn't watch")
	}
	decodeResult(t, env.as(t, env.reviewer, "unwatchItem", map[string]any{"item_id": item2}))
	decodeResult(t, env.send(t, "assign", map[string]any{"item_id": item2, "assignee_actor_id": nil}))
	decodeResult(t, env.send(t, "assign", map[string]any{"item_id": item2, "assignee_actor_id": reviewerID}))
	if got := env.watching(t, env.reviewer, item2); got == nil || *got {
		t.Fatal("assignment overrode an explicit unwatch")
	}
}

// A mention of someone who can't see a confidential item doesn't make them
// watch it, so it can't later notify them.
func TestWatching_MentionWithoutAccessIsIgnored(t *testing.T) {
	env := newWatchEnv(t)
	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item1, "confidential": true, "embargo_until": nil}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": watchComment, "item_id": item1, "body_md": "cc " + mention("Grace", reviewerID)}))
	decodeResult(t, env.send(t, "grantItemAccess", map[string]any{"item_id": item1, "actor_id": reviewerID}))
	env.reviewer = env.issue(t, reviewerID, "", "items:read", "confidential:read")
	if got := env.watching(t, env.reviewer, item1); got == nil || *got {
		t.Fatal("a mention without access made the person watch")
	}
	// Editing the comment doesn't count the old mention again.
	decodeResult(t, env.send(t, "editComment", map[string]any{"comment_id": watchComment, "body_md": "cc " + mention("Grace", reviewerID) + " please"}))
	if got := env.watching(t, env.reviewer, item1); got == nil || *got {
		t.Fatal("an unchanged mention counted again")
	}
}
