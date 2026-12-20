package api

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/store"
)

const (
	update1 = "0193a5e0-0000-7000-8000-00000000f901"
	update2 = "0193a5e0-0000-7000-8000-00000000f902"
	update3 = "0193a5e0-0000-7000-8000-00000000f903"
)

type projectUpdatesResponse struct {
	Updates []struct {
		ID            string  `json:"id"`
		ProjectID     string  `json:"project_id"`
		AuthorActorID string  `json:"author_actor_id"`
		OnBehalfOfID  *string `json:"on_behalf_of_actor_id"`
		Health        string  `json:"health"`
		BodyMD        string  `json:"body_md"`
		CreatedAt     string  `json:"created_at"`
	} `json:"updates"`
	NextCursor *string `json:"next_cursor"`
}

func TestProjectUpdates_PostListAndDelete(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "postProjectUpdate", map[string]any{
		"update_id": update1, "project_id": newProject, "health": "on_track", "body_md": "Shipped the <b>beta</b>.",
	}))
	env.lastEvent(t, "project_update.posted")
	env.clock.Advance(time.Minute)
	decodeResult(t, env.send(t, "postProjectUpdate", map[string]any{
		"update_id": update2, "project_id": newProject, "health": "at_risk", "body_md": "Sign-in is late.",
	}))

	var list projectUpdatesResponse
	if code := env.getJSON(t, "/v1/projects/"+newProject+"/updates", env.token, &list); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if len(list.Updates) != 2 || list.Updates[0].ID != update2 || list.Updates[1].ID != update1 || list.NextCursor != nil {
		t.Fatalf("updates = %+v", list)
	}
	first := list.Updates[1]
	if first.Health != "on_track" || first.BodyMD != "Shipped the beta." || first.AuthorActorID != testHumanID ||
		first.OnBehalfOfID != nil || first.ProjectID != newProject {
		t.Fatalf("first update = %+v", first)
	}

	// Paging, newest first.
	var page, rest projectUpdatesResponse
	env.getJSON(t, "/v1/projects/"+newProject+"/updates?limit=1", env.token, &page)
	if len(page.Updates) != 1 || page.Updates[0].ID != update2 || page.NextCursor == nil {
		t.Fatalf("page = %+v", page)
	}
	env.getJSON(t, "/v1/projects/"+newProject+"/updates?limit=1&cursor="+*page.NextCursor, env.token, &rest)
	if len(rest.Updates) != 1 || rest.Updates[0].ID != update1 {
		t.Fatalf("rest = %+v", rest)
	}

	decodeResult(t, env.send(t, "deleteProjectUpdate", map[string]any{"update_id": update1}))
	env.lastEvent(t, "project_update.deleted")
	env.getJSON(t, "/v1/projects/"+newProject+"/updates", env.token, &list)
	if len(list.Updates) != 1 || list.Updates[0].ID != update2 {
		t.Fatalf("after delete = %+v", list)
	}
	// Deleting it again is applied without an event.
	if res := decodeResult(t, env.send(t, "deleteProjectUpdate", map[string]any{"update_id": update1})); res.Status != "applied" {
		t.Fatalf("second delete = %+v", res)
	}

	assertProblem(t, env.get("/v1/projects/0193a5e0-0000-7000-8000-00000000f999/updates", "Bearer "+env.token), http.StatusNotFound, "project.not_found")
	assertProblem(t, env.get("/v1/projects/not-a-uuid/updates", "Bearer "+env.token), http.StatusNotFound, "project.not_found")
}

func TestProjectUpdates_Rejections(t *testing.T) {
	env := newItemsEnv(t)
	env.colleague(t)
	grace := env.issue(t, reviewerID, "", "projects:read", "projects:write")
	decodeResult(t, env.send(t, "postProjectUpdate", map[string]any{"update_id": update1, "project_id": newProject, "health": "off_track", "body_md": "Blocked."}))
	decodeResult(t, env.sendAs(t, grace, "postProjectUpdate", map[string]any{"update_id": update2, "project_id": newProject, "health": "on_track", "body_md": "Unblocked."}))

	tests := []struct {
		name     string
		token    string
		mutation string
		args     map[string]any
		status   int
		reason   string
	}{
		{"unknown health", env.token, "postProjectUpdate", map[string]any{"update_id": update3, "project_id": newProject, "health": "fine", "body_md": "x"}, 400, "mutation.args_invalid"},
		{"empty body", env.token, "postProjectUpdate", map[string]any{"update_id": update3, "project_id": newProject, "health": "on_track", "body_md": " "}, 400, "mutation.args_invalid"},
		{"unknown project", env.token, "postProjectUpdate", map[string]any{"update_id": update3, "project_id": otherProj, "health": "on_track", "body_md": "x"}, 404, "project.not_found"},
		{"id taken", env.token, "postProjectUpdate", map[string]any{"update_id": update1, "project_id": newProject, "health": "on_track", "body_md": "x"}, 400, "mutation.id_conflict"},
		{"someone else's update", grace, "deleteProjectUpdate", map[string]any{"update_id": update1}, 403, "project_update.not_allowed"},
		{"unknown update", env.token, "deleteProjectUpdate", map[string]any{"update_id": update3}, 404, "project_update.not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.sendAs(t, tt.token, tt.mutation, tt.args), tt.status, tt.reason)
		})
	}

	// An admin may delete anyone's update.
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}
	decodeResult(t, env.send(t, "deleteProjectUpdate", map[string]any{"update_id": update2}))

	// An archived project takes no new updates.
	decodeResult(t, env.send(t, "archiveProject", map[string]any{"project_id": newProject}))
	assertProblem(t, env.send(t, "postProjectUpdate", map[string]any{"update_id": update3, "project_id": newProject, "health": "on_track", "body_md": "x"}), 400, "project.archived")
}

func TestProjectUpdates_LatestOnProject(t *testing.T) {
	env := newItemsEnv(t)
	type detail struct {
		LatestUpdate *struct {
			ID     string `json:"id"`
			Health string `json:"health"`
		} `json:"latest_update"`
	}
	latest := func() *string {
		t.Helper()
		var d detail
		if code := env.getJSON(t, "/v1/projects/"+newProject, env.token, &d); code != http.StatusOK {
			t.Fatalf("GET project = %d", code)
		}
		if d.LatestUpdate == nil {
			return nil
		}
		s := d.LatestUpdate.ID + "/" + d.LatestUpdate.Health
		return &s
	}
	if got := latest(); got != nil {
		t.Fatalf("latest before any update = %s", *got)
	}
	decodeResult(t, env.send(t, "postProjectUpdate", map[string]any{"update_id": update1, "project_id": newProject, "health": "on_track", "body_md": "Fine."}))
	env.clock.Advance(time.Minute)
	decodeResult(t, env.send(t, "postProjectUpdate", map[string]any{"update_id": update2, "project_id": newProject, "health": "at_risk", "body_md": "Late."}))
	if got := latest(); got == nil || *got != update2+"/at_risk" {
		t.Fatalf("latest = %v", got)
	}
	decodeResult(t, env.send(t, "deleteProjectUpdate", map[string]any{"update_id": update2}))
	if got := latest(); got == nil || *got != update1+"/on_track" {
		t.Fatalf("latest after delete = %v", got)
	}
}

func TestProjectUpdates_LatestInProjectList(t *testing.T) {
	env := newItemsEnv(t)
	type list struct {
		Projects []struct {
			ID string `json:"id"`
		} `json:"projects"`
		LatestUpdates []struct {
			ID        string `json:"id"`
			ProjectID string `json:"project_id"`
			Health    string `json:"health"`
		} `json:"latest_updates"`
	}
	read := func() []string {
		t.Helper()
		var l list
		if code := env.getJSON(t, "/v1/projects", env.token, &l); code != http.StatusOK {
			t.Fatalf("GET projects = %d", code)
		}
		if l.LatestUpdates == nil {
			t.Fatal("latest_updates missing")
		}
		out := []string{}
		for _, u := range l.LatestUpdates {
			out = append(out, u.ProjectID+"/"+u.ID+"/"+u.Health)
		}
		return out
	}
	if got := read(); len(got) != 0 {
		t.Fatalf("latest before any update = %v", got)
	}
	decodeResult(t, env.send(t, "postProjectUpdate", map[string]any{"update_id": update1, "project_id": newProject, "health": "on_track", "body_md": "Fine."}))
	env.clock.Advance(time.Minute)
	decodeResult(t, env.send(t, "postProjectUpdate", map[string]any{"update_id": update2, "project_id": newProject, "health": "off_track", "body_md": "Blocked."}))
	if got := read(); !slices.Equal(got, []string{newProject + "/" + update2 + "/off_track"}) {
		t.Fatalf("latest = %v", got)
	}
	decodeResult(t, env.send(t, "deleteProjectUpdate", map[string]any{"update_id": update2}))
	if got := read(); !slices.Equal(got, []string{newProject + "/" + update1 + "/on_track"}) {
		t.Fatalf("latest after delete = %v", got)
	}
}
