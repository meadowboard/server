package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

const (
	comment1 = "0193a5e0-0000-7000-8000-00000000f501"
	comment2 = "0193a5e0-0000-7000-8000-00000000f502"
	comment3 = "0193a5e0-0000-7000-8000-00000000f503"
)

func TestLinks_AddAndRemove(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "one"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "two"}))
	link := map[string]any{"from_item_id": item1, "to_item_id": item2, "kind": "blocks"}

	res := decodeResult(t, env.send(t, "linkItems", link))
	links := env.item(t, item2).Links
	if len(links) != 1 || links[0].FromItemID != item1 || links[0].Kind != "blocks" {
		t.Fatalf("links = %+v", links)
	}
	ev := env.lastEvent(t, "item.link_added")
	if ev.Subject.ID != item1 || ev.Seq != res.Seq || env.item(t, item1).Item.Version != 2 {
		t.Fatalf("item.link_added = %+v", ev)
	}
	// Linking again is applied without an event.
	if again := decodeResult(t, env.send(t, "linkItems", link)); again.Seq != res.Seq {
		t.Fatalf("relink = %+v", again)
	}

	decodeResult(t, env.send(t, "unlinkItems", link))
	if links := env.item(t, item2).Links; len(links) != 0 {
		t.Fatalf("links = %+v", links)
	}
	env.lastEvent(t, "item.link_removed")
	decodeResult(t, env.send(t, "unlinkItems", link))

	assertProblem(t, env.send(t, "linkItems", map[string]any{"from_item_id": item1, "to_item_id": item1, "kind": "relates"}), 422, "link.self")
	assertProblem(t, env.send(t, "linkItems", map[string]any{"from_item_id": item1, "to_item_id": "0193a5e0-0000-7000-8000-00000000f1ff", "kind": "relates"}), 404, "item.not_found")
}

func TestLinks_HiddenTargetIsNotFound(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "open"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "secret", "confidential": true}))
	noConfidential := env.issue(t, testHumanID, "", "items:write")
	env.n++
	rec := env.mutate(t, noConfidential, map[string]any{"client_mutation_id": mutationID(env.n), "name": "linkItems", "version": 1,
		"args": map[string]any{"from_item_id": item1, "to_item_id": item2, "kind": "relates"}})
	assertProblem(t, rec, 404, "item.not_found")
}

type commentListResponse struct {
	Comments []struct {
		ID         string  `json:"id"`
		AuthorID   string  `json:"author_actor_id"`
		OnBehalfOf *string `json:"on_behalf_of_actor_id"`
		BodyMD     string  `json:"body_md"`
		EditedAt   *string `json:"edited_at"`
	} `json:"comments"`
	NextCursor *string `json:"next_cursor"`
}

func (e *itemsEnv) comments(t *testing.T, path string) commentListResponse {
	t.Helper()
	rec := e.get(path, "Bearer "+e.token)
	var out commentListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body)
	}
	return out
}

func TestComments_AddEditDeleteAndList(t *testing.T) {
	env := newItemsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:write", "items:write", "items:read", "comments:write", "comments:read")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x"}))

	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": comment1, "item_id": item1, "body_md": "First <b>!</b>"}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": comment2, "item_id": item1, "body_md": "Second"}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": comment3, "item_id": item1, "body_md": "Third"}))
	created := env.lastEvent(t, "comment.created")
	if created.Subject.Kind != "comment" || created.Subject.ID != comment3 || created.Subject.ProjectID != newProject {
		t.Fatalf("comment.created = %+v", created)
	}

	page := env.comments(t, "/v1/items/"+item1+"/comments?limit=2")
	if len(page.Comments) != 2 || page.Comments[0].BodyMD != "First !" || page.Comments[0].AuthorID != testHumanID || page.Comments[0].OnBehalfOf != nil || page.NextCursor == nil {
		t.Fatalf("page = %+v", page)
	}
	rest := env.comments(t, "/v1/items/"+item1+"/comments?limit=2&cursor="+*page.NextCursor)
	if len(rest.Comments) != 1 || rest.Comments[0].ID != comment3 || rest.NextCursor != nil {
		t.Fatalf("rest = %+v", rest)
	}

	decodeResult(t, env.send(t, "editComment", map[string]any{"comment_id": comment1, "body_md": "First, edited"}))
	if c := env.comments(t, "/v1/items/"+item1+"/comments").Comments[0]; c.BodyMD != "First, edited" || c.EditedAt == nil {
		t.Fatalf("edited = %+v", c)
	}
	env.lastEvent(t, "comment.edited")

	res := decodeResult(t, env.send(t, "deleteComment", map[string]any{"comment_id": comment2}))
	if n := len(env.comments(t, "/v1/items/"+item1+"/comments").Comments); n != 2 {
		t.Fatalf("comments = %d, want 2", n)
	}
	ev := env.lastEvent(t, "comment.deleted")
	if ev.Seq != res.Seq {
		t.Fatalf("comment.deleted = %+v", ev)
	}
	if again := decodeResult(t, env.send(t, "deleteComment", map[string]any{"comment_id": comment2})); again.Seq != res.Seq {
		t.Fatalf("second delete = %+v", again)
	}

	assertProblem(t, env.send(t, "addComment", map[string]any{"comment_id": comment1, "item_id": item1, "body_md": "dup"}), 400, "mutation.id_conflict")
	assertProblem(t, env.send(t, "addComment", map[string]any{"comment_id": "0193a5e0-0000-7000-8000-00000000f5ff", "item_id": item1, "body_md": "<p></p>"}), 400, "mutation.args_invalid")
	assertProblem(t, env.send(t, "editComment", map[string]any{"comment_id": comment2, "body_md": "gone"}), 404, "comment.not_found")
	if rec := env.get("/v1/items/0193a5e0-0000-7000-8000-00000000f1ff/comments", "Bearer "+env.token); rec.Code != http.StatusNotFound {
		t.Fatalf("comments of an unknown item = %d", rec.Code)
	}
}

func TestComments_OnlyAuthorsEditAndAdminsDelete(t *testing.T) {
	env := newProposalsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:write", "items:write", "items:read", "comments:write", "comments:read")
	reviewer := env.issue(t, reviewerID, "", "comments:write")
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": comment1, "item_id": item1, "body_md": "mine"}))

	assertProblem(t, env.as(t, reviewer, "editComment", map[string]any{"comment_id": comment1, "body_md": "theirs"}), 403, "comment.not_author")
	assertProblem(t, env.as(t, reviewer, "deleteComment", map[string]any{"comment_id": comment1}), 403, "comment.not_allowed")

	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "admin"}
	decodeResult(t, env.as(t, reviewer, "deleteComment", map[string]any{"comment_id": comment1}))
}

func TestComments_Replies(t *testing.T) {
	env := newItemsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:write", "items:write", "items:read", "comments:write", "comments:read")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "y"}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": comment1, "item_id": item1, "body_md": "Question?"}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": comment2, "item_id": item1, "parent_comment_id": comment1, "body_md": "Answer."}))

	created := env.lastEvent(t, "comment.created")
	var payload struct {
		Comment struct {
			ParentCommentID *string `json:"parent_comment_id"`
		} `json:"comment"`
	}
	if err := json.Unmarshal(created.Payload, &payload); err != nil || payload.Comment.ParentCommentID == nil || *payload.Comment.ParentCommentID != comment1 {
		t.Fatalf("comment.created = %s", created.Payload)
	}
	rec := env.get("/v1/items/"+item1+"/comments", "Bearer "+env.token)
	var list struct {
		Comments []struct {
			ID              string  `json:"id"`
			ParentCommentID *string `json:"parent_comment_id"`
		} `json:"comments"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Comments) != 2 || list.Comments[0].ParentCommentID != nil ||
		list.Comments[1].ParentCommentID == nil || *list.Comments[1].ParentCommentID != comment1 {
		t.Fatalf("comments = %s", rec.Body)
	}

	// Replies are one level deep, on the same item.
	assertProblem(t, env.send(t, "addComment", map[string]any{"comment_id": comment3, "item_id": item1, "parent_comment_id": comment2, "body_md": "Deeper"}), 422, "comment.parent_invalid")
	assertProblem(t, env.send(t, "addComment", map[string]any{"comment_id": comment3, "item_id": item2, "parent_comment_id": comment1, "body_md": "Elsewhere"}), 422, "comment.parent_invalid")
	assertProblem(t, env.send(t, "addComment", map[string]any{"comment_id": comment3, "item_id": item1, "parent_comment_id": "0193a5e0-0000-7000-8000-00000000f5ff", "body_md": "?"}), 404, "comment.not_found")

	// Deleting the comment deletes its reply, with an event for each.
	res := decodeResult(t, env.send(t, "deleteComment", map[string]any{"comment_id": comment1}))
	if n := len(env.comments(t, "/v1/items/"+item1+"/comments").Comments); n != 0 {
		t.Fatalf("comments = %d, want 0", n)
	}
	evs, err := env.db.EventsAfter(t.Context(), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var deleted []string
	for _, e := range evs {
		if e.Type == "comment.deleted" {
			deleted = append(deleted, e.Subject.ID)
		}
	}
	if len(deleted) != 2 || deleted[0] != comment2 || deleted[1] != comment1 || evs[len(evs)-1].Seq != res.Seq {
		t.Fatalf("deleted = %v", deleted)
	}
	// Deleting the reply afterwards is applied without an event.
	if again := decodeResult(t, env.send(t, "deleteComment", map[string]any{"comment_id": comment2})); again.Seq != res.Seq {
		t.Fatalf("delete reply again = %+v", again)
	}
}
