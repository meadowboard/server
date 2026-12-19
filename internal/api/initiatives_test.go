package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

const (
	initiative1 = "0193a5e0-0000-7000-8000-00000000fb01"
	initiative2 = "0193a5e0-0000-7000-8000-00000000fb02"
	initiative3 = "0193a5e0-0000-7000-8000-00000000fb03"
)

func (e *itemsEnv) initiatives(t *testing.T, token string) []wire.Initiative {
	t.Helper()
	var out struct {
		Initiatives []wire.Initiative `json:"initiatives"`
	}
	if code := e.getJSON(t, "/v1/initiatives", token, &out); code != http.StatusOK {
		t.Fatalf("initiatives: status %d", code)
	}
	return out.Initiatives
}

func TestInitiatives_CreateUpdateProjectsDelete(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	decodeResult(t, env.send(t, "createInitiative", map[string]any{
		"initiative_id": initiative1, "name": " Launch in Germany ", "description_md": "Go <i>live</i>.", "lead_actor_id": testHumanID, "target_on": "2027-06-30",
	}))
	env.lastEvent(t, "initiative.created")
	decodeResult(t, env.send(t, "createInitiative", map[string]any{"initiative_id": initiative2, "name": "Accessibility audit"}))

	list := env.initiatives(t, env.token)
	if len(list) != 2 || list[0].ID != initiative2 || list[1].ID != initiative1 {
		t.Fatalf("initiatives = %+v", list)
	}
	launch := list[1]
	if launch.Name != "Launch in Germany" || launch.DescriptionMD != "Go live." || launch.Status != "planned" || launch.LeadActorID == nil ||
		*launch.LeadActorID != testHumanID || launch.TargetOn == nil || *launch.TargetOn != "2027-06-30" || len(launch.ProjectIDs) != 0 || launch.Version != 1 {
		t.Fatalf("launch = %+v", launch)
	}

	// Projects of any team join and leave; repeating either changes nothing.
	decodeResult(t, env.send(t, "addInitiativeProject", map[string]any{"initiative_id": initiative1, "project_id": newProject}))
	added := env.lastEvent(t, "initiative.project_added")
	if added.Subject.Kind != "initiative" || added.Subject.ID != initiative1 || added.Subject.ProjectID != newProject {
		t.Fatalf("subject = %+v", added.Subject)
	}
	decodeResult(t, env.send(t, "addInitiativeProject", map[string]any{"initiative_id": initiative1, "project_id": otherProj}))
	seq := env.headSeq(t)
	decodeResult(t, env.send(t, "addInitiativeProject", map[string]any{"initiative_id": initiative1, "project_id": otherProj}))
	if env.headSeq(t) != seq {
		t.Fatal("adding a project twice wrote an event")
	}
	want := []string{newProject, otherProj}
	slices.Sort(want)
	if got := env.initiatives(t, env.token)[1].ProjectIDs; !slices.Equal(got, want) {
		t.Fatalf("project_ids = %v", got)
	}

	decodeResult(t, env.send(t, "updateInitiative", map[string]any{"initiative_id": initiative1,
		"fields": map[string]any{"status": "active", "lead_actor_id": nil, "target_on": nil, "name": "Launch in Germany"}}))
	updated := env.lastEvent(t, "initiative.updated")
	var payload struct {
		Changes map[string]json.RawMessage `json:"changes"`
		Version int64                      `json:"version"`
	}
	if err := json.Unmarshal(updated.Payload, &payload); err != nil || len(payload.Changes) != 3 || payload.Version != 2 {
		t.Fatalf("payload = %s", updated.Payload)
	}
	if got := env.initiatives(t, env.token)[1]; got.Status != "active" || got.LeadActorID != nil || got.TargetOn != nil {
		t.Fatalf("after update = %+v", got)
	}

	decodeResult(t, env.send(t, "removeInitiativeProject", map[string]any{"initiative_id": initiative1, "project_id": otherProj}))
	env.lastEvent(t, "initiative.project_removed")
	if got := env.initiatives(t, env.token)[1].ProjectIDs; !slices.Equal(got, []string{newProject}) {
		t.Fatalf("after remove = %v", got)
	}

	cfg := env.config(t, env.token)
	if len(cfg.Initiatives) != 2 {
		t.Fatalf("config initiatives = %+v", cfg.Initiatives)
	}

	decodeResult(t, env.send(t, "deleteInitiative", map[string]any{"initiative_id": initiative1}))
	env.lastEvent(t, "initiative.deleted")
	if res := decodeResult(t, env.send(t, "deleteInitiative", map[string]any{"initiative_id": initiative1})); res.Status != "applied" {
		t.Fatalf("second delete = %+v", res)
	}
	if list := env.initiatives(t, env.token); len(list) != 1 || list[0].ID != initiative2 {
		t.Fatalf("after delete = %+v", list)
	}
}

func TestInitiatives_Rejections(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	decodeResult(t, env.send(t, "createInitiative", map[string]any{"initiative_id": initiative1, "name": "Launch"}))
	decodeResult(t, env.send(t, "createInitiative", map[string]any{"initiative_id": initiative2, "name": "Audit"}))
	decodeResult(t, env.send(t, "archiveProject", map[string]any{"project_id": otherProj}))
	const nobody = "0193a5e0-0000-7000-8000-00000000f999"

	tests := []struct {
		name     string
		mutation string
		args     map[string]any
		status   int
		reason   string
	}{
		{"blank name", "createInitiative", map[string]any{"initiative_id": initiative3, "name": " "}, 400, "mutation.args_invalid"},
		{"unknown status", "createInitiative", map[string]any{"initiative_id": initiative3, "name": "X", "status": "paused"}, 400, "mutation.args_invalid"},
		{"name taken", "createInitiative", map[string]any{"initiative_id": initiative3, "name": "LAUNCH"}, 422, "initiative.name_taken"},
		{"unknown lead", "createInitiative", map[string]any{"initiative_id": initiative3, "name": "X", "lead_actor_id": nobody}, 422, "initiative.lead_not_member"},
		{"id taken", "createInitiative", map[string]any{"initiative_id": initiative1, "name": "X"}, 400, "mutation.id_conflict"},
		{"rename onto another", "updateInitiative", map[string]any{"initiative_id": initiative2, "fields": map[string]any{"name": "launch"}}, 422, "initiative.name_taken"},
		{"unknown initiative", "updateInitiative", map[string]any{"initiative_id": initiative3, "fields": map[string]any{"name": "X"}}, 404, "initiative.not_found"},
		{"unknown project", "addInitiativeProject", map[string]any{"initiative_id": initiative1, "project_id": nobody}, 404, "project.not_found"},
		{"archived project", "addInitiativeProject", map[string]any{"initiative_id": initiative1, "project_id": otherProj}, 400, "project.archived"},
		{"never existed", "deleteInitiative", map[string]any{"initiative_id": initiative3}, 404, "initiative.not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.send(t, tt.mutation, tt.args), tt.status, tt.reason)
		})
	}
}

// An initiative never tells a reader about a project they can't see.
func TestInitiatives_HidePrivateProjects(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	env.colleague(t)
	grace := env.issue(t, reviewerID, "", "projects:read", "projects:write", "items:read")
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": otherProj, "fields": map[string]any{"visibility": "private"}}))
	decodeResult(t, env.send(t, "createInitiative", map[string]any{"initiative_id": initiative1, "name": "Launch"}))
	decodeResult(t, env.send(t, "addInitiativeProject", map[string]any{"initiative_id": initiative1, "project_id": newProject}))
	decodeResult(t, env.send(t, "addInitiativeProject", map[string]any{"initiative_id": initiative1, "project_id": otherProj}))

	if got := env.initiatives(t, grace); len(got) != 1 || !slices.Equal(got[0].ProjectIDs, []string{newProject}) {
		t.Fatalf("grace sees %+v", got)
	}
	if got := env.initiatives(t, env.token)[0].ProjectIDs; len(got) != 2 {
		t.Fatalf("a member of both sees %v", got)
	}
	// Grace's feed has the event about the project she sees, not the other.
	if types := env.feedTypes(t, grace, initiative1); fmt.Sprint(types) != "[initiative.created initiative.project_added]" {
		t.Fatalf("grace's feed = %v", types)
	}
	if types := env.feedTypes(t, env.token, initiative1); len(types) != 3 {
		t.Fatalf("own feed = %v", types)
	}
	// She can't put the hidden project in or take it out.
	assertProblem(t, env.sendAs(t, grace, "removeInitiativeProject", map[string]any{"initiative_id": initiative1, "project_id": otherProj}), 404, "project.not_found")

	// Guests see no initiatives and can't change them.
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "guest"}
	if got := env.initiatives(t, grace); len(got) != 0 {
		t.Fatalf("a guest sees %+v", got)
	}
	if types := env.feedTypes(t, grace, initiative1); len(types) != 0 {
		t.Fatalf("a guest's feed = %v", types)
	}
	assertProblem(t, env.sendAs(t, grace, "createInitiative", map[string]any{"initiative_id": initiative2, "name": "Mine"}), 403, "permission.denied")
	assertProblem(t, env.sendAs(t, grace, "updateInitiative", map[string]any{"initiative_id": initiative1, "fields": map[string]any{"name": "X"}}), 404, "initiative.not_found")
}

func TestInitiatives_ChangeSetRevert(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}
	decodeResult(t, env.send(t, "createInitiative", map[string]any{"initiative_id": initiative1, "name": "Launch", "status": "active", "target_on": "2027-06-30"}))
	decodeResult(t, env.send(t, "addInitiativeProject", map[string]any{"initiative_id": initiative1, "project_id": newProject}))
	decodeResult(t, env.send(t, "createInitiative", map[string]any{"initiative_id": initiative2, "name": "Audit"}))
	before := env.initiatives(t, env.token)

	steps := []any{
		map[string]any{"name": "createInitiative", "version": 1, "args": map[string]any{"initiative_id": map[string]any{"$new": "i"}, "name": "Mobile"}},
		map[string]any{"name": "updateInitiative", "version": 1, "args": map[string]any{"initiative_id": initiative2, "fields": map[string]any{"status": "completed", "lead_actor_id": testHumanID}}},
		map[string]any{"name": "addInitiativeProject", "version": 1, "args": map[string]any{"initiative_id": initiative2, "project_id": otherProj}},
		map[string]any{"name": "deleteInitiative", "version": 1, "args": map[string]any{"initiative_id": initiative1}},
	}
	decodeResult(t, env.send(t, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "Plan", "steps": steps}))
	version, _ := env.db.ConfigVersion(t.Context())
	decodeResult(t, env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetA, "expected_config_version": version}))
	if names := initiativeNames(env.initiatives(t, env.token)); fmt.Sprint(names) != "[Audit Mobile]" {
		t.Fatalf("after apply = %v", names)
	}

	decodeResult(t, env.send(t, "revertChangeSet", map[string]any{"change_set_id": changeSetA, "revert_change_set_id": changeSetB, "title": "Undo"}))
	version, _ = env.db.ConfigVersion(t.Context())
	decodeResult(t, env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetB, "expected_config_version": version}))
	after := env.initiatives(t, env.token)
	if len(after) != len(before) {
		t.Fatalf("after revert = %+v", after)
	}
	for i := range after {
		b, a := before[i], after[i]
		if a.ID != b.ID || a.Name != b.Name || a.Status != b.Status || a.DescriptionMD != b.DescriptionMD || !sameIDPtr(a.TargetOn, b.TargetOn) ||
			!sameIDPtr(a.LeadActorID, b.LeadActorID) || !slices.Equal(a.ProjectIDs, b.ProjectIDs) {
			t.Fatalf("initiative %d after revert = %+v, want %+v", i, a, b)
		}
	}
}

func sameIDPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func initiativeNames(list []wire.Initiative) []string {
	out := []string{}
	for _, in := range list {
		out = append(out, in.Name)
	}
	return out
}
