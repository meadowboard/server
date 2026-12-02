package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

func (e *proposalsEnv) project(t *testing.T, token, id string) (projectDetailJSON, int) {
	t.Helper()
	rec := e.get("/v1/projects/"+id, "Bearer "+token)
	var d projectDetailJSON
	_ = json.Unmarshal(rec.Body.Bytes(), &d)
	return d, rec.Code
}

func TestUpdateProject_RenamesAndChangesVisibility(t *testing.T) {
	env := newProposalsEnv(t)
	reviewer := env.issue(t, reviewerID, "", "projects:read", "projects:write")

	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"name": " Web shop ", "visibility": "private"}}))
	ev := env.lastEvent(t, "project.updated")
	var p struct {
		Changes map[string]struct{ From, To string } `json:"changes"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	if p.Changes["name"].To != "Web shop" || p.Changes["visibility"].From != "workspace" || ev.Subject.Kind != "project" {
		t.Fatalf("project.updated = %+v %s", ev, ev.Payload)
	}
	// The caller became a member, so it keeps access; the reviewer isn't one.
	if _, code := env.project(t, env.token, newProject); code != http.StatusOK {
		t.Fatalf("caller lost the project: %d", code)
	}
	if ev := env.lastEvent(t, "project.member_added"); !strings.Contains(string(ev.Payload), testHumanID) {
		t.Fatalf("project.member_added = %s", ev.Payload)
	}
	if _, code := env.project(t, reviewer, newProject); code != http.StatusNotFound {
		t.Fatalf("reviewer sees the private project: %d", code)
	}
	assertProblem(t, env.as(t, reviewer, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"name": "x"}}), 404, "project.not_found")

	// Nothing to change: no event.
	res := decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"name": "Web shop"}}))
	if res.Seq != ev.Seq {
		t.Fatalf("no-op = %+v", res)
	}
}

func TestArchiveProject_BlocksChangesUntilRestored(t *testing.T) {
	env := newProposalsEnv(t)
	res := decodeResult(t, env.send(t, "archiveProject", map[string]any{"project_id": newProject}))
	env.lastEvent(t, "project.archived")
	if again := decodeResult(t, env.send(t, "archiveProject", map[string]any{"project_id": newProject})); again.Seq != res.Seq {
		t.Fatalf("second archive = %+v", again)
	}
	assertProblem(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}), 400, "project.archived")
	assertProblem(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"name": "x"}}), 400, "project.archived")

	decodeResult(t, env.send(t, "unarchiveProject", map[string]any{"project_id": newProject}))
	env.lastEvent(t, "project.unarchived")
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}))
}

func TestProjectMembers(t *testing.T) {
	env := newProposalsEnv(t)
	reviewer := env.issue(t, reviewerID, "", "projects:read", "projects:write")
	const private = "0193a5e0-0000-7000-8000-00000000f003"
	body := createProjectBody(2, private, "PRV")
	body["args"].(map[string]any)["visibility"] = "private"
	decodeResult(t, env.mutate(t, env.token, body))

	// A workspace member who isn't a project member can't see or manage it.
	assertProblem(t, env.as(t, reviewer, "addProjectMember", map[string]any{"project_id": private, "actor_id": reviewerID}), 404, "project.not_found")

	decodeResult(t, env.send(t, "addProjectMember", map[string]any{"project_id": private, "actor_id": reviewerID}))
	added := env.lastEvent(t, "project.member_added")
	if _, code := env.project(t, reviewer, private); code != http.StatusOK {
		t.Fatalf("new member can't see the project: %d", code)
	}
	if again := decodeResult(t, env.send(t, "addProjectMember", map[string]any{"project_id": private, "actor_id": reviewerID})); again.Seq != added.Seq {
		t.Fatalf("second add = %+v", again)
	}
	assertProblem(t, env.send(t, "addProjectMember", map[string]any{"project_id": private, "actor_id": "0193a5e0-0000-7000-8000-00000000a0ff"}), 404, "actor.not_found")

	// Members manage members, including removing themselves.
	decodeResult(t, env.as(t, reviewer, "removeProjectMember", map[string]any{"project_id": private, "actor_id": testHumanID}))
	env.lastEvent(t, "project.member_removed")
	assertProblem(t, env.as(t, reviewer, "removeProjectMember", map[string]any{"project_id": private, "actor_id": reviewerID}), 422, "project.last_member")

	// Guests can't manage members, even of projects they belong to.
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "guest"}
	assertProblem(t, env.as(t, reviewer, "addProjectMember", map[string]any{"project_id": private, "actor_id": testHumanID}), 403, "permission.denied")
	assertProblem(t, env.as(t, reviewer, "archiveProject", map[string]any{"project_id": private}), 403, "permission.denied")
}
