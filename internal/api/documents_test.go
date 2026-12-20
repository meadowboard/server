package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

const (
	doc1 = "0193a5e0-0000-7000-8000-00000000fd01"
	doc2 = "0193a5e0-0000-7000-8000-00000000fd02"
	doc3 = "0193a5e0-0000-7000-8000-00000000fd03"
)

type documentJSON struct {
	ID               string `json:"id"`
	ProjectID        string `json:"project_id"`
	Title            string `json:"title"`
	BodyMD           string `json:"body_md"`
	CreatedByActorID string `json:"created_by_actor_id"`
	UpdatedByActorID string `json:"updated_by_actor_id"`
	CreatedAt        string `json:"created_at"`
	UpdatedAt        string `json:"updated_at"`
	Version          int64  `json:"version"`
}

type documentsResponse struct {
	Documents  []documentJSON `json:"documents"`
	NextCursor *string        `json:"next_cursor"`
}

func TestDocuments_CreateEditListAndDelete(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createDocument", map[string]any{
		"document_id": doc1, "project_id": newProject, "title": "  Launch plan ", "body_md": "Ship the <b>beta</b>.",
	}))
	env.lastEvent(t, "document.created")
	env.clock.Advance(time.Minute)
	decodeResult(t, env.send(t, "createDocument", map[string]any{"document_id": doc2, "project_id": newProject, "title": "Notes"}))

	var got documentJSON
	if code := env.getJSON(t, "/v1/documents/"+doc1, env.token, &got); code != http.StatusOK {
		t.Fatalf("get status = %d", code)
	}
	if got.Title != "Launch plan" || got.BodyMD != "Ship the beta." || got.Version != 1 || got.ProjectID != newProject ||
		got.CreatedByActorID != testHumanID || got.UpdatedByActorID != testHumanID {
		t.Fatalf("document = %+v", got)
	}

	// Newest change first; editing doc1 moves it to the top.
	var list documentsResponse
	env.getJSON(t, "/v1/projects/"+newProject+"/documents", env.token, &list)
	if len(list.Documents) != 2 || list.Documents[0].ID != doc2 || list.Documents[1].ID != doc1 || list.NextCursor != nil {
		t.Fatalf("documents = %+v", list)
	}
	env.clock.Advance(time.Minute)
	decodeResult(t, env.send(t, "updateDocument", map[string]any{"document_id": doc1, "expected_version": 1,
		"fields": map[string]any{"body_md": "Ship the beta in May."}}))
	ev := env.lastEvent(t, "document.updated")
	var payload struct {
		Changes map[string]struct{ From, To string } `json:"changes"`
		Version int64                                `json:"version"`
	}
	if err := json.Unmarshal(ev.Payload, &payload); err != nil || payload.Version != 2 || len(payload.Changes) != 1 ||
		payload.Changes["body_md"].To != "Ship the beta in May." {
		t.Fatalf("payload = %s", ev.Payload)
	}

	var page, rest documentsResponse
	env.getJSON(t, "/v1/projects/"+newProject+"/documents?limit=1", env.token, &page)
	if len(page.Documents) != 1 || page.Documents[0].ID != doc1 || page.Documents[0].Version != 2 || page.NextCursor == nil {
		t.Fatalf("page = %+v", page)
	}
	env.getJSON(t, "/v1/projects/"+newProject+"/documents?limit=1&cursor="+*page.NextCursor, env.token, &rest)
	if len(rest.Documents) != 1 || rest.Documents[0].ID != doc2 {
		t.Fatalf("rest = %+v", rest)
	}

	// A change based on an old version conflicts and changes nothing.
	res := decodeResult(t, env.send(t, "updateDocument", map[string]any{"document_id": doc1, "expected_version": 1,
		"fields": map[string]any{"title": "Stale"}}))
	var current struct {
		Title   string `json:"title"`
		BodyMD  string `json:"body_md"`
		Version int64  `json:"version"`
	}
	if res.Status != "conflict" || json.Unmarshal(res.Current, &current) != nil || current.Version != 2 || current.Title != "Launch plan" ||
		current.BodyMD != "Ship the beta in May." {
		t.Fatalf("stale update = %+v (%s)", res, res.Current)
	}
	// Without expected_version the last writer wins; no change, no event.
	decodeResult(t, env.send(t, "updateDocument", map[string]any{"document_id": doc1, "fields": map[string]any{"title": "Launch plan"}}))
	env.getJSON(t, "/v1/documents/"+doc1, env.token, &got)
	if got.Version != 2 {
		t.Fatalf("unchanged document version = %d", got.Version)
	}

	decodeResult(t, env.send(t, "deleteDocument", map[string]any{"document_id": doc1}))
	env.lastEvent(t, "document.deleted")
	assertProblem(t, env.get("/v1/documents/"+doc1, "Bearer "+env.token), http.StatusNotFound, "document.not_found")
	if res := decodeResult(t, env.send(t, "deleteDocument", map[string]any{"document_id": doc1})); res.Status != "applied" {
		t.Fatalf("second delete = %+v", res)
	}

	assertProblem(t, env.get("/v1/projects/0193a5e0-0000-7000-8000-00000000f999/documents", "Bearer "+env.token), http.StatusNotFound, "project.not_found")
	assertProblem(t, env.get("/v1/documents/not-a-uuid", "Bearer "+env.token), http.StatusNotFound, "document.not_found")
}

func TestDocuments_Rejections(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createDocument", map[string]any{"document_id": doc1, "project_id": newProject, "title": "Plan"}))

	tests := []struct {
		name     string
		mutation string
		args     map[string]any
		status   int
		reason   string
	}{
		{"blank title", "createDocument", map[string]any{"document_id": doc2, "project_id": newProject, "title": "  "}, 400, "mutation.args_invalid"},
		{"unknown project", "createDocument", map[string]any{"document_id": doc2, "project_id": otherProj, "title": "x"}, 404, "project.not_found"},
		{"id taken", "createDocument", map[string]any{"document_id": doc1, "project_id": newProject, "title": "x"}, 400, "mutation.id_conflict"},
		{"no fields", "updateDocument", map[string]any{"document_id": doc1, "fields": map[string]any{}}, 400, "mutation.args_invalid"},
		{"blank new title", "updateDocument", map[string]any{"document_id": doc1, "fields": map[string]any{"title": ""}}, 400, "mutation.args_invalid"},
		{"unknown document", "updateDocument", map[string]any{"document_id": doc3, "fields": map[string]any{"title": "x"}}, 404, "document.not_found"},
		{"delete unknown document", "deleteDocument", map[string]any{"document_id": doc3}, 404, "document.not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.send(t, tt.mutation, tt.args), tt.status, tt.reason)
		})
	}

	// An archived project's documents are read-only.
	decodeResult(t, env.send(t, "archiveProject", map[string]any{"project_id": newProject}))
	assertProblem(t, env.send(t, "updateDocument", map[string]any{"document_id": doc1, "fields": map[string]any{"title": "x"}}), 400, "project.archived")
	assertProblem(t, env.send(t, "createDocument", map[string]any{"document_id": doc2, "project_id": newProject, "title": "x"}), 400, "project.archived")
}

// A private project's documents don't reach people outside it: not
// through reads, writes or the event feed.
func TestDocuments_PrivateProjectsDontLeak(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	env.colleague(t)
	grace := env.issue(t, reviewerID, "", "projects:read", "projects:write", "items:read")
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": otherProj, "fields": map[string]any{"visibility": "private"}}))
	decodeResult(t, env.send(t, "createDocument", map[string]any{"document_id": doc1, "project_id": otherProj, "title": "Secret plan"}))
	decodeResult(t, env.send(t, "createDocument", map[string]any{"document_id": doc2, "project_id": newProject, "title": "Open plan"}))

	assertProblem(t, env.get("/v1/documents/"+doc1, "Bearer "+grace), http.StatusNotFound, "document.not_found")
	assertProblem(t, env.get("/v1/projects/"+otherProj+"/documents", "Bearer "+grace), http.StatusNotFound, "project.not_found")
	assertProblem(t, env.sendAs(t, grace, "updateDocument", map[string]any{"document_id": doc1, "fields": map[string]any{"title": "Mine"}}), 404, "document.not_found")
	assertProblem(t, env.sendAs(t, grace, "deleteDocument", map[string]any{"document_id": doc1}), 404, "document.not_found")
	if types := env.feedTypes(t, grace, doc1); len(types) != 0 {
		t.Fatalf("grace's feed has %v", types)
	}
	// The open project's document is hers to read and edit.
	if types := env.feedTypes(t, grace, doc2); len(types) != 1 || types[0] != "document.created" {
		t.Fatalf("grace's feed for the open document = %v", types)
	}
	decodeResult(t, env.sendAs(t, grace, "updateDocument", map[string]any{"document_id": doc2, "fields": map[string]any{"body_md": "Hers too."}}))
}
