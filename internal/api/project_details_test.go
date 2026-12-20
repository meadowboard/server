package api

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestProjectDetails_DefaultsAndUpdates(t *testing.T) {
	env := newItemsEnv(t)
	p := env.workflow(t).Project
	if p.DescriptionMD != "" || p.LeadActorID != nil || !slices.Equal(p.Features, []string{"cycles"}) {
		t.Fatalf("new project = %+v", p)
	}
	env.colleague(t)

	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{
		"description_md": "The <i>web</i> client", "lead_actor_id": reviewerID, "features": []string{"releases", "estimates", "cycles"},
	}}))
	p = env.workflow(t).Project
	if p.DescriptionMD != "The web client" || p.LeadActorID == nil || *p.LeadActorID != reviewerID || !slices.Equal(p.Features, []string{"cycles", "estimates", "releases"}) {
		t.Fatalf("project = %+v", p)
	}
	var payload struct {
		Changes map[string]struct{ From, To any } `json:"changes"`
	}
	_ = json.Unmarshal(env.lastEvent(t, "project.updated").Payload, &payload)
	if len(payload.Changes) != 3 || payload.Changes["lead_actor_id"].From != nil || payload.Changes["lead_actor_id"].To != reviewerID {
		t.Fatalf("payload = %+v", payload)
	}

	// The same features in another order change nothing; clearing the lead does.
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"features": []string{"estimates", "releases", "cycles"}, "lead_actor_id": nil}}))
	_ = json.Unmarshal(env.lastEvent(t, "project.updated").Payload, &payload)
	if p := env.workflow(t).Project; p.LeadActorID != nil || p.Version != 3 {
		t.Fatalf("project = %+v", p)
	}
}

func TestProjectDetails_Rejections(t *testing.T) {
	env := newItemsEnv(t)
	tests := []struct {
		name   string
		fields map[string]any
		status int
		reason string
	}{
		{"unknown lead", map[string]any{"lead_actor_id": "0193a5e0-0000-7000-8000-00000000ffff"}, 422, "project.lead_invalid"},
		{"unknown feature", map[string]any{"features": []string{"sprints"}}, 400, "mutation.args_invalid"},
		{"repeated feature", map[string]any{"features": []string{"cycles", "cycles"}}, 400, "mutation.args_invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": tt.fields}), tt.status, tt.reason)
		})
	}
}

func TestProjectDetails_CreateWithLead(t *testing.T) {
	env := newItemsEnv(t)
	env.colleague(t)
	decodeResult(t, env.send(t, "createProject", map[string]any{
		"project_id": otherProj, "key": "APP", "name": "App", "visibility": "private",
		"lead_actor_id": reviewerID, "features": []string{}, "description_md": "Mobile",
	}))
	var d projectDetailJSON
	_ = json.Unmarshal(env.get("/v1/projects/"+otherProj, "Bearer "+env.token).Body.Bytes(), &d)
	if d.Project.LeadActorID == nil || *d.Project.LeadActorID != reviewerID || len(d.Project.Features) != 0 || d.Project.DescriptionMD != "Mobile" {
		t.Fatalf("project = %+v", d.Project)
	}
	// The lead of a private project can see it.
	grace := env.issue(t, reviewerID, "", "projects:read")
	if rec := env.get("/v1/projects/"+otherProj, "Bearer "+grace); rec.Code != 200 {
		t.Fatalf("lead gets %d", rec.Code)
	}
	assertProblem(t, env.send(t, "createProject", map[string]any{"project_id": "0193a5e0-0000-7000-8000-00000000f003", "key": "BAD", "name": "x", "lead_actor_id": "0193a5e0-0000-7000-8000-00000000ffff"}), 422, "project.lead_invalid")
}

func TestProjectDetails_Icon(t *testing.T) {
	env := newItemsEnv(t)
	if p := env.workflow(t).Project; p.Icon != nil {
		t.Fatalf("new project icon = %v", *p.Icon)
	}
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"icon": "🚀"}}))
	if p := env.workflow(t).Project; p.Icon == nil || *p.Icon != "🚀" {
		t.Fatalf("project = %+v", p)
	}
	var payload struct {
		Changes map[string]struct{ From, To any } `json:"changes"`
	}
	_ = json.Unmarshal(env.lastEvent(t, "project.updated").Payload, &payload)
	if len(payload.Changes) != 1 || payload.Changes["icon"].From != nil || payload.Changes["icon"].To != "🚀" {
		t.Fatalf("payload = %+v", payload)
	}
	// Setting the same icon changes nothing; null clears it.
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"icon": "🚀"}}))
	if v := env.workflow(t).Project.Version; v != 2 {
		t.Fatalf("unchanged icon bumped the version to %d", v)
	}
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"icon": nil}}))
	if p := env.workflow(t).Project; p.Icon != nil || p.Version != 3 {
		t.Fatalf("project = %+v", p)
	}

	for _, icon := range []any{"", "WEB", "🚀🚀 ", 3} {
		assertProblem(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"icon": icon}}), 400, "mutation.args_invalid")
	}
	decodeResult(t, env.send(t, "createProject", map[string]any{"project_id": otherProj, "key": "APP", "name": "App", "icon": "🇨🇿"}))
	var d projectDetailJSON
	_ = json.Unmarshal(env.get("/v1/projects/"+otherProj, "Bearer "+env.token).Body.Bytes(), &d)
	if d.Project.Icon == nil || *d.Project.Icon != "🇨🇿" {
		t.Fatalf("created project = %+v", d.Project)
	}
	assertProblem(t, env.send(t, "createProject", map[string]any{"project_id": "0193a5e0-0000-7000-8000-00000000f003", "key": "BAD", "name": "x", "icon": "x"}), 400, "mutation.args_invalid")
}

func TestProjectDetails_Dates(t *testing.T) {
	env := newItemsEnv(t)
	if p := env.workflow(t).Project; p.StartsOn != nil || p.TargetOn != nil {
		t.Fatalf("new project = %+v", p)
	}
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"starts_on": "2027-01-04", "target_on": "2027-03-31"}}))
	if p := env.workflow(t).Project; p.StartsOn == nil || *p.StartsOn != "2027-01-04" || p.TargetOn == nil || *p.TargetOn != "2027-03-31" {
		t.Fatalf("project = %+v", p)
	}
	var payload struct {
		Changes map[string]struct{ From, To any } `json:"changes"`
	}
	_ = json.Unmarshal(env.lastEvent(t, "project.updated").Payload, &payload)
	if len(payload.Changes) != 2 || payload.Changes["starts_on"].From != nil || payload.Changes["target_on"].To != "2027-03-31" {
		t.Fatalf("payload = %+v", payload)
	}

	// Each date is checked against the other one after the change.
	assertProblem(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"target_on": "2027-01-01"}}), 422, "project.dates_invalid")
	assertProblem(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"starts_on": "2027-04-01"}}), 422, "project.dates_invalid")
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"starts_on": nil, "target_on": "2027-01-01"}}))
	if p := env.workflow(t).Project; p.StartsOn != nil || *p.TargetOn != "2027-01-01" || p.Version != 3 {
		t.Fatalf("project = %+v", p)
	}
	assertProblem(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"target_on": "31.3.2027"}}), 400, "mutation.args_invalid")

	decodeResult(t, env.send(t, "createProject", map[string]any{"project_id": otherProj, "key": "APP", "name": "App", "starts_on": "2027-02-01", "target_on": "2027-02-01"}))
	var d projectDetailJSON
	_ = json.Unmarshal(env.get("/v1/projects/"+otherProj, "Bearer "+env.token).Body.Bytes(), &d)
	if d.Project.StartsOn == nil || *d.Project.StartsOn != "2027-02-01" || *d.Project.TargetOn != "2027-02-01" {
		t.Fatalf("created project = %+v", d.Project)
	}
	assertProblem(t, env.send(t, "createProject", map[string]any{"project_id": "0193a5e0-0000-7000-8000-00000000f003", "key": "BAD", "name": "x",
		"starts_on": "2027-02-02", "target_on": "2027-02-01"}), 422, "project.dates_invalid")
}

func TestProjectDetails_State(t *testing.T) {
	env := newItemsEnv(t)
	if s := env.workflow(t).Project.State; s != "active" {
		t.Fatalf("new project state = %q", s)
	}
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"state": "paused"}}))
	if p := env.workflow(t).Project; p.State != "paused" || p.Version != 2 {
		t.Fatalf("project = %+v", p)
	}
	var payload struct {
		Changes map[string]struct{ From, To any } `json:"changes"`
	}
	_ = json.Unmarshal(env.lastEvent(t, "project.updated").Payload, &payload)
	if len(payload.Changes) != 1 || payload.Changes["state"].From != "active" || payload.Changes["state"].To != "paused" {
		t.Fatalf("payload = %+v", payload)
	}
	// The same state changes nothing.
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"state": "paused"}}))
	if v := env.workflow(t).Project.Version; v != 2 {
		t.Fatalf("version = %d", v)
	}
	assertProblem(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"state": "done"}}), 400, "mutation.args_invalid")

	decodeResult(t, env.send(t, "createProject", map[string]any{"project_id": otherProj, "key": "APP", "name": "App", "state": "planned"}))
	var d projectDetailJSON
	_ = json.Unmarshal(env.get("/v1/projects/"+otherProj, "Bearer "+env.token).Body.Bytes(), &d)
	if d.Project.State != "planned" {
		t.Fatalf("created project = %+v", d.Project)
	}
	ev := env.lastEvent(t, "project.created")
	if !strings.Contains(string(ev.Payload), `"state": "planned"`) {
		t.Fatalf("project.created = %s", ev.Payload)
	}
}

func TestProjects_ListByState(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createProject", map[string]any{"project_id": otherProj, "key": "APP", "name": "App", "state": "planned"}))
	keys := func(query string) []string {
		t.Helper()
		rec := env.get("/v1/projects"+query, "Bearer "+env.token)
		if rec.Code != 200 {
			t.Fatalf("GET %s = %d %s", query, rec.Code, rec.Body)
		}
		var out projectListJSON
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		var ks []string
		for _, p := range out.Projects {
			ks = append(ks, p.Key)
		}
		return ks
	}
	all := keys("")
	if len(all) < 2 {
		t.Fatalf("all projects = %v", all)
	}
	if got := keys("?state=planned"); len(got) != 1 || got[0] != "APP" {
		t.Fatalf("planned = %v", got)
	}
	if got := keys("?state=active"); len(got) != len(all)-1 || slices.Contains(got, "APP") {
		t.Fatalf("active = %v, all = %v", got, all)
	}
	if got := keys("?state=paused"); len(got) != 0 {
		t.Fatalf("paused = %v", got)
	}
	if rec := env.get("/v1/projects?state=done", "Bearer "+env.token); rec.Code != 400 {
		t.Fatalf("invalid state = %d", rec.Code)
	}
}
