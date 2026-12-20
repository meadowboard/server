package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"
)

type reactionView struct {
	Emoji    string   `json:"emoji"`
	ActorIDs []string `json:"actor_ids"`
}

func (e *itemsEnv) reactions(t *testing.T, commentID string) []reactionView {
	t.Helper()
	rec := e.get("/v1/items/"+item1+"/comments", "Bearer "+e.token)
	var out struct {
		Comments []struct {
			ID        string         `json:"id"`
			Reactions []reactionView `json:"reactions"`
		} `json:"comments"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("GET comments = %d %s", rec.Code, rec.Body)
	}
	for _, c := range out.Comments {
		if c.ID == commentID {
			if c.Reactions == nil {
				t.Fatalf("comment %s has no reactions array: %s", commentID, rec.Body)
			}
			return c.Reactions
		}
	}
	t.Fatalf("comment %s not listed", commentID)
	return nil
}

func TestReactions_AddAndRemove(t *testing.T) {
	env := newItemsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:write", "items:write", "items:read", "comments:write", "comments:read")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x"}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": comment1, "item_id": item1, "body_md": "Ship it?"}))
	if got := env.reactions(t, comment1); len(got) != 0 {
		t.Fatalf("new comment reactions = %+v", got)
	}

	res := decodeResult(t, env.send(t, "addReaction", map[string]any{"comment_id": comment1, "emoji": "👍"}))
	ev := env.lastEvent(t, "comment.reaction_added")
	var payload map[string]string
	if err := json.Unmarshal(ev.Payload, &payload); err != nil || ev.Seq != res.Seq || ev.Subject.ID != comment1 || ev.Subject.ProjectID != newProject ||
		payload["emoji"] != "👍" || payload["actor_id"] != testHumanID || payload["item_id"] != item1 {
		t.Fatalf("comment.reaction_added = %+v %s", ev, ev.Payload)
	}
	// Reacting again is applied without an event.
	if again := decodeResult(t, env.send(t, "addReaction", map[string]any{"comment_id": comment1, "emoji": "👍"})); again.Seq != res.Seq {
		t.Fatalf("repeat = %+v", again)
	}

	env.colleague(t)
	grace := env.issue(t, reviewerID, "", "items:read", "comments:write", "comments:read")
	for _, emoji := range []string{"🎉", "👍"} {
		env.clock.Advance(time.Second)
		env.n++
		decodeResult(t, env.mutate(t, grace, map[string]any{"client_mutation_id": mutationID(env.n), "name": "addReaction", "version": 1,
			"args": map[string]any{"comment_id": comment1, "emoji": emoji}}))
	}
	got := env.reactions(t, comment1)
	want := []reactionView{{"👍", []string{testHumanID, reviewerID}}, {"🎉", []string{reviewerID}}}
	if !slices.EqualFunc(got, want, func(a, b reactionView) bool { return a.Emoji == b.Emoji && slices.Equal(a.ActorIDs, b.ActorIDs) }) {
		t.Fatalf("reactions = %+v, want %+v", got, want)
	}

	// Removing takes back only the caller's own reaction.
	res = decodeResult(t, env.send(t, "removeReaction", map[string]any{"comment_id": comment1, "emoji": "🎉"}))
	if again := env.lastEvent(t, "comment.reaction_added"); again.Seq > res.Seq {
		t.Fatalf("unexpected event")
	}
	res = decodeResult(t, env.send(t, "removeReaction", map[string]any{"comment_id": comment1, "emoji": "👍"}))
	if ev := env.lastEvent(t, "comment.reaction_removed"); ev.Seq != res.Seq {
		t.Fatalf("comment.reaction_removed = %+v", ev)
	}
	got = env.reactions(t, comment1)
	// The order follows each emoji's earliest remaining reaction.
	want = []reactionView{{"🎉", []string{reviewerID}}, {"👍", []string{reviewerID}}}
	if !slices.EqualFunc(got, want, func(a, b reactionView) bool { return a.Emoji == b.Emoji && slices.Equal(a.ActorIDs, b.ActorIDs) }) {
		t.Fatalf("after remove = %+v, want %+v", got, want)
	}

	// Deleting the comment takes its reactions with it.
	decodeResult(t, env.send(t, "deleteComment", map[string]any{"comment_id": comment1}))
	assertProblem(t, env.send(t, "removeReaction", map[string]any{"comment_id": comment1, "emoji": "👍"}), 404, "comment.not_found")
}

func TestReactions_Rejections(t *testing.T) {
	env := newItemsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:write", "items:write", "items:read", "comments:write", "comments:read")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x"}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": comment1, "item_id": item1, "body_md": "Hi"}))

	for _, emoji := range []string{"", "lol", "👍 ", "+"} {
		assertProblem(t, env.send(t, "addReaction", map[string]any{"comment_id": comment1, "emoji": emoji}), 400, "mutation.args_invalid")
	}
	assertProblem(t, env.send(t, "addReaction", map[string]any{"comment_id": comment2, "emoji": "👍"}), 404, "comment.not_found")

	// At most 20 different emoji; the ones already there stay usable.
	emoji := []string{"😀", "😁", "😂", "😃", "😄", "😅", "😆", "😇", "😈", "😉", "😊", "😋", "😌", "😍", "😎", "😏", "😐", "😑", "😒", "😓"}
	for _, e := range emoji {
		decodeResult(t, env.send(t, "addReaction", map[string]any{"comment_id": comment1, "emoji": e}))
	}
	assertProblem(t, env.send(t, "addReaction", map[string]any{"comment_id": comment1, "emoji": "😔"}), 422, "comment.reaction_limit_reached")
	env.colleague(t)
	grace := env.issue(t, reviewerID, "", "items:read", "comments:write", "comments:read")
	env.n++
	decodeResult(t, env.mutate(t, grace, map[string]any{"client_mutation_id": mutationID(env.n), "name": "addReaction", "version": 1,
		"args": map[string]any{"comment_id": comment1, "emoji": "😀"}}))

	// Without comments:write the caller can't react.
	reader := env.issue(t, reviewerID, "", "items:read", "comments:read")
	env.n++
	rec := env.mutate(t, reader, map[string]any{"client_mutation_id": mutationID(env.n), "name": "addReaction", "version": 1,
		"args": map[string]any{"comment_id": comment1, "emoji": "👍"}})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("without comments:write = %d %s", rec.Code, rec.Body)
	}
}

func TestReactions_HiddenCommentIsNotFound(t *testing.T) {
	env := newItemsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:write", "items:write", "items:read", "comments:write", "comments:read", "confidential:read")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "secret", "confidential": true}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": comment1, "item_id": item1, "body_md": "Hush"}))
	decodeResult(t, env.send(t, "addReaction", map[string]any{"comment_id": comment1, "emoji": "👀"}))

	env.colleague(t)
	noConfidential := env.issue(t, reviewerID, "", "items:read", "comments:write", "comments:read")
	env.n++
	rec := env.mutate(t, noConfidential, map[string]any{"client_mutation_id": mutationID(env.n), "name": "addReaction", "version": 1,
		"args": map[string]any{"comment_id": comment1, "emoji": "👍"}})
	assertProblem(t, rec, 404, "comment.not_found")
}
