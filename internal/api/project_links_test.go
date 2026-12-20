package api

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

const (
	plink1 = "0193a5e0-0000-7000-8000-00000000fe21"
	plink2 = "0193a5e0-0000-7000-8000-00000000fe22"
	plink3 = "0193a5e0-0000-7000-8000-00000000fe23"
)

type projectLinksResponse struct {
	Links []struct {
		ID               string `json:"id"`
		ProjectID        string `json:"project_id"`
		URL              string `json:"url"`
		Title            string `json:"title"`
		CreatedByActorID string `json:"created_by_actor_id"`
	} `json:"links"`
}

func TestProjectLinks_AddListAndRemove(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "addProjectLink", map[string]any{"link_id": plink1, "project_id": newProject, "url": "https://example.com/design", "title": " Designs "}))
	env.lastEvent(t, "project_link.added")
	env.clock.Advance(time.Minute)
	decodeResult(t, env.send(t, "addProjectLink", map[string]any{"link_id": plink2, "project_id": newProject, "url": "https://example.com/chat", "title": "Chat"}))

	var list projectLinksResponse
	if code := env.getJSON(t, "/v1/projects/"+newProject+"/links", env.token, &list); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if len(list.Links) != 2 || list.Links[0].ID != plink1 || list.Links[1].ID != plink2 {
		t.Fatalf("links = %+v", list)
	}
	if l := list.Links[0]; l.Title != "Designs" || l.URL != "https://example.com/design" || l.CreatedByActorID != testHumanID || l.ProjectID != newProject {
		t.Fatalf("first link = %+v", l)
	}

	decodeResult(t, env.send(t, "removeProjectLink", map[string]any{"link_id": plink1}))
	env.lastEvent(t, "project_link.removed")
	env.getJSON(t, "/v1/projects/"+newProject+"/links", env.token, &list)
	if len(list.Links) != 1 || list.Links[0].ID != plink2 {
		t.Fatalf("after remove = %+v", list)
	}
	if res := decodeResult(t, env.send(t, "removeProjectLink", map[string]any{"link_id": plink1})); res.Status != "applied" {
		t.Fatalf("second remove = %+v", res)
	}
	assertProblem(t, env.get("/v1/projects/0193a5e0-0000-7000-8000-00000000f999/links", "Bearer "+env.token), http.StatusNotFound, "project.not_found")
}

func TestProjectLinks_Rejections(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "addProjectLink", map[string]any{"link_id": plink1, "project_id": newProject, "url": "https://example.com", "title": "x"}))
	args := func(url, title string) map[string]any {
		return map[string]any{"link_id": plink2, "project_id": newProject, "url": url, "title": title}
	}
	tests := []struct {
		name   string
		args   map[string]any
		status int
		reason string
	}{
		{"http", args("http://example.com", "x"), 400, "mutation.args_invalid"},
		{"user info", args("https://me:secret@example.com", "x"), 400, "mutation.args_invalid"},
		{"blank title", args("https://example.com", " "), 400, "mutation.args_invalid"},
		{"unknown project", map[string]any{"link_id": plink2, "project_id": otherProj, "url": "https://example.com", "title": "x"}, 404, "project.not_found"},
		{"id taken", map[string]any{"link_id": plink1, "project_id": newProject, "url": "https://example.com", "title": "x"}, 400, "mutation.id_conflict"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.send(t, "addProjectLink", tt.args), tt.status, tt.reason)
		})
	}
	assertProblem(t, env.send(t, "removeProjectLink", map[string]any{"link_id": plink3}), 404, "project_link.not_found")

	// At most 50 links.
	for i := 1; i < maxLinksForTest; i++ {
		decodeResult(t, env.send(t, "addProjectLink", map[string]any{"link_id": fmt.Sprintf("0193a5e0-0000-7000-8000-0000000fe%03d", i), "project_id": newProject, "url": "https://example.com", "title": "x"}))
	}
	assertProblem(t, env.send(t, "addProjectLink", args("https://example.com", "x")), 422, "project.links_full")

	decodeResult(t, env.send(t, "archiveProject", map[string]any{"project_id": newProject}))
	assertProblem(t, env.send(t, "removeProjectLink", map[string]any{"link_id": plink1}), 400, "project.archived")
}

const maxLinksForTest = 50

// A private project's links don't reach people outside it.
func TestProjectLinks_PrivateProjectsDontLeak(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	env.colleague(t)
	grace := env.issue(t, reviewerID, "", "projects:read", "projects:write", "items:read")
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": otherProj, "fields": map[string]any{"visibility": "private"}}))
	decodeResult(t, env.send(t, "addProjectLink", map[string]any{"link_id": plink1, "project_id": otherProj, "url": "https://example.com/secret", "title": "Secret"}))

	assertProblem(t, env.get("/v1/projects/"+otherProj+"/links", "Bearer "+grace), http.StatusNotFound, "project.not_found")
	assertProblem(t, env.sendAs(t, grace, "removeProjectLink", map[string]any{"link_id": plink1}), 404, "project_link.not_found")
	if types := env.feedTypes(t, grace, plink1); len(types) != 0 {
		t.Fatalf("grace's feed has %v", types)
	}
}
