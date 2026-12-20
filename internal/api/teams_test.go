package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

const (
	teamWeb  = "0193a5e0-0000-7000-8000-00000000e001"
	teamCore = "0193a5e0-0000-7000-8000-00000000e002"
)

func (e *itemsEnv) teams(t *testing.T, token, query string) teamListJSON {
	t.Helper()
	var out teamListJSON
	rec := e.get("/v1/teams"+query, "Bearer "+token)
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("list teams = %d %s", rec.Code, rec.Body)
	}
	return out
}

func (e *itemsEnv) projectKeys(t *testing.T, token, query string) []string {
	t.Helper()
	var out projectListJSON
	rec := e.get("/v1/projects"+query, "Bearer "+token)
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("list projects = %d %s", rec.Code, rec.Body)
	}
	keys := []string{}
	for _, p := range out.Projects {
		keys = append(keys, p.Key)
	}
	return keys
}

func TestTeams_Lifecycle(t *testing.T) {
	env := newItemsEnv(t)
	env.colleague(t)
	decodeResult(t, env.send(t, "createTeam", map[string]any{"team_id": teamWeb, "key": "WEB", "name": "  Web  ", "description_md": "Clients"}))
	var created struct {
		Team struct {
			Name, ColorToken string
			MemberActorIDs   []string `json:"member_actor_ids"`
		} `json:"team"`
	}
	_ = json.Unmarshal(env.lastEvent(t, "team.created").Payload, &created)
	if created.Team.Name != "Web" || !slices.Equal(created.Team.MemberActorIDs, []string{testHumanID}) {
		t.Fatalf("team.created = %+v", created)
	}
	assertProblem(t, env.send(t, "createTeam", map[string]any{"team_id": teamCore, "key": "WEB", "name": "Again"}), 422, "team.key_taken")
	assertProblem(t, env.send(t, "createTeam", map[string]any{"team_id": teamCore, "key": "web", "name": "Lower"}), 400, "mutation.args_invalid")
	decodeResult(t, env.send(t, "createTeam", map[string]any{"team_id": teamCore, "key": "CORE", "name": "Core", "color_token": "teal"}))

	list := env.teams(t, env.token, "?limit=1")
	if len(list.Teams) != 1 || list.Teams[0].Key != "CORE" || list.NextCursor == nil {
		t.Fatalf("first page = %+v", list)
	}

	decodeResult(t, env.send(t, "updateTeam", map[string]any{"team_id": teamWeb, "fields": map[string]any{"name": "Web clients", "color_token": "blue"}}))
	decodeResult(t, env.send(t, "addTeamMember", map[string]any{"team_id": teamWeb, "actor_id": reviewerID}))
	env.lastEvent(t, "team.member_added")
	var team struct {
		Name, Key      string
		ColorToken     string   `json:"color_token"`
		MemberActorIDs []string `json:"member_actor_ids"`
		Version        int64
	}
	rec := env.get("/v1/teams/"+teamWeb, "Bearer "+env.token)
	_ = json.Unmarshal(rec.Body.Bytes(), &team)
	if team.Name != "Web clients" || team.ColorToken != "blue" || len(team.MemberActorIDs) != 2 || team.Version != 2 {
		t.Fatalf("team = %d %+v", rec.Code, team)
	}
	var updated struct {
		Changes map[string]struct{ From, To string } `json:"changes"`
	}
	_ = json.Unmarshal(env.lastEvent(t, "team.updated").Payload, &updated)
	if len(updated.Changes) != 2 || updated.Changes["name"].To != "Web clients" {
		t.Fatalf("team.updated = %+v", updated)
	}
	assertProblem(t, env.send(t, "addTeamMember", map[string]any{"team_id": teamWeb, "actor_id": "0193a5e0-0000-7000-8000-00000000ffff"}), 404, "actor.not_found")

	// A team with projects can't be deleted.
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"team_id": teamWeb}}))
	if keys := env.projectKeys(t, env.token, "?team="+teamWeb); !slices.Equal(keys, []string{"WEB"}) {
		t.Fatalf("team projects = %v", keys)
	}
	if keys := env.projectKeys(t, env.token, "?team="+teamCore); len(keys) != 0 {
		t.Fatalf("core projects = %v", keys)
	}
	assertProblem(t, env.send(t, "deleteTeam", map[string]any{"team_id": teamWeb}), 422, "team.has_projects")
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"team_id": nil}}))
	var changed struct {
		Changes map[string]struct{ From, To *string } `json:"changes"`
	}
	_ = json.Unmarshal(env.lastEvent(t, "project.updated").Payload, &changed)
	if c := changed.Changes["team_id"]; c.From == nil || *c.From != teamWeb || c.To != nil {
		t.Fatalf("project.updated = %+v", changed)
	}
	decodeResult(t, env.send(t, "deleteTeam", map[string]any{"team_id": teamWeb}))
	env.lastEvent(t, "team.deleted")
	if rec := env.get("/v1/teams/"+teamWeb, "Bearer "+env.token); rec.Code != http.StatusNotFound {
		t.Fatalf("deleted team = %d", rec.Code)
	}
	assertProblem(t, env.send(t, "updateTeam", map[string]any{"team_id": teamWeb, "fields": map[string]any{"name": "x"}}), 404, "team.not_found")
	assertProblem(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"team_id": teamWeb}}), 422, "team.not_found")
}

// Members of a team see its private projects, and only while they are in
// it.
func TestTeams_MembersSeePrivateProjects(t *testing.T) {
	env := newItemsEnv(t)
	env.colleague(t)
	grace := env.issue(t, reviewerID, "", "projects:read", "items:read")
	decodeResult(t, env.send(t, "createTeam", map[string]any{"team_id": teamWeb, "key": "WEB", "name": "Web"}))
	decodeResult(t, env.send(t, "createProject", map[string]any{"project_id": otherProj, "key": "SEC", "name": "Secret", "visibility": "private", "team_id": teamWeb}))

	if rec := env.get("/v1/projects/"+otherProj, "Bearer "+grace); rec.Code != http.StatusNotFound {
		t.Fatalf("outsider gets %d", rec.Code)
	}
	if keys := env.projectKeys(t, grace, ""); slices.Contains(keys, "SEC") {
		t.Fatalf("outsider lists %v", keys)
	}
	decodeResult(t, env.send(t, "addTeamMember", map[string]any{"team_id": teamWeb, "actor_id": reviewerID}))
	if rec := env.get("/v1/projects/"+otherProj, "Bearer "+grace); rec.Code != http.StatusOK {
		t.Fatalf("team member gets %d", rec.Code)
	}
	if keys := env.projectKeys(t, grace, "?team="+teamWeb); !slices.Equal(keys, []string{"SEC"}) {
		t.Fatalf("team member lists %v", keys)
	}
	decodeResult(t, env.send(t, "removeTeamMember", map[string]any{"team_id": teamWeb, "actor_id": reviewerID}))
	env.lastEvent(t, "team.member_removed")
	if rec := env.get("/v1/projects/"+otherProj, "Bearer "+grace); rec.Code != http.StatusNotFound {
		t.Fatalf("former member gets %d", rec.Code)
	}
}

func TestTeams_Permissions(t *testing.T) {
	env := newItemsEnv(t)
	env.colleague(t)
	grace := env.issue(t, reviewerID, "", "projects:read", "projects:write")
	decodeResult(t, env.send(t, "createTeam", map[string]any{"team_id": teamWeb, "key": "WEB", "name": "Web"}))

	// A member outside the team may not change it or move projects into it.
	assertProblem(t, env.sendAs(t, grace, "updateTeam", map[string]any{"team_id": teamWeb, "fields": map[string]any{"name": "Mine"}}), 403, "permission.denied")
	assertProblem(t, env.sendAs(t, grace, "addTeamMember", map[string]any{"team_id": teamWeb, "actor_id": reviewerID}), 403, "permission.denied")
	assertProblem(t, env.sendAs(t, grace, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"team_id": teamWeb}}), 403, "permission.denied")

	// Inside the team, it may.
	decodeResult(t, env.send(t, "addTeamMember", map[string]any{"team_id": teamWeb, "actor_id": reviewerID}))
	decodeResult(t, env.sendAs(t, grace, "updateTeam", map[string]any{"team_id": teamWeb, "fields": map[string]any{"name": "Ours"}}))
	decodeResult(t, env.sendAs(t, grace, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"team_id": teamWeb}}))

	// Guests can't create teams and see only the teams they are in.
	decodeResult(t, env.send(t, "createTeam", map[string]any{"team_id": teamCore, "key": "CORE", "name": "Core"}))
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "guest"}
	assertProblem(t, env.sendAs(t, grace, "createTeam", map[string]any{"team_id": "0193a5e0-0000-7000-8000-00000000e003", "key": "OPS", "name": "Ops"}), 403, "permission.denied")
	list := env.teams(t, grace, "")
	if len(list.Teams) != 1 || list.Teams[0].Key != "WEB" {
		t.Fatalf("guest teams = %+v", list.Teams)
	}
	if rec := env.get("/v1/teams/"+teamCore, "Bearer "+grace); rec.Code != http.StatusNotFound {
		t.Fatalf("guest gets another team: %d", rec.Code)
	}
	// The guest sees the team's workspace project through the team.
	if keys := env.projectKeys(t, grace, ""); !slices.Equal(keys, []string{"WEB"}) {
		t.Fatalf("guest projects = %v", keys)
	}
}

func TestTeams_Icon(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createTeam", map[string]any{"team_id": teamWeb, "key": "WEB", "name": "Web", "icon": "🌱"}))
	icon := func() *string {
		t.Helper()
		list := env.teams(t, env.token, "")
		if len(list.Teams) != 1 {
			t.Fatalf("teams = %+v", list)
		}
		return list.Teams[0].Icon
	}
	if got := icon(); got == nil || *got != "🌱" {
		t.Fatalf("icon = %v", got)
	}
	decodeResult(t, env.send(t, "updateTeam", map[string]any{"team_id": teamWeb, "fields": map[string]any{"icon": "🇨🇿"}}))
	ev := env.lastEvent(t, "team.updated")
	var p struct {
		Changes map[string]struct{ From, To *string } `json:"changes"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	if c, ok := p.Changes["icon"]; !ok || len(p.Changes) != 1 || c.From == nil || *c.From != "🌱" || c.To == nil || *c.To != "🇨🇿" {
		t.Fatalf("payload = %s", ev.Payload)
	}
	// The same icon again changes nothing; null restores the default.
	if res := decodeResult(t, env.send(t, "updateTeam", map[string]any{"team_id": teamWeb, "fields": map[string]any{"icon": "🇨🇿"}})); res.Status != "applied" {
		t.Fatalf("same icon = %+v", res)
	}
	decodeResult(t, env.send(t, "updateTeam", map[string]any{"team_id": teamWeb, "fields": map[string]any{"icon": nil}}))
	if got := icon(); got != nil {
		t.Fatalf("icon after clearing = %q", *got)
	}
	assertProblem(t, env.send(t, "createTeam", map[string]any{"team_id": teamCore, "key": "CORE", "name": "Core", "icon": "C"}), 400, "mutation.args_invalid")
	assertProblem(t, env.send(t, "updateTeam", map[string]any{"team_id": teamWeb, "fields": map[string]any{"icon": "web"}}), 400, "mutation.args_invalid")
}
