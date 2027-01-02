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
	intake1 = "0193a5e0-0000-7000-8000-00000000fc01"
	intake2 = "0193a5e0-0000-7000-8000-00000000fc02"
	intake3 = "0193a5e0-0000-7000-8000-00000000fc03"
)

func (e *itemsEnv) intakes(t *testing.T, token string) []wire.Intake {
	t.Helper()
	var out struct {
		Intakes []wire.Intake `json:"intakes"`
	}
	if code := e.getJSON(t, "/v1/intakes", token, &out); code != http.StatusOK {
		t.Fatalf("intakes: status %d", code)
	}
	return out.Intakes
}

// asAdmin makes the test's person a workspace admin: only owners and
// admins change intakes.
func (e *itemsEnv) asAdmin() {
	e.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}
}

func TestIntakes_CreateListUpdateDelete(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	env.asAdmin()
	env.colleague(t)
	decodeResult(t, env.send(t, "createIntake", map[string]any{
		"intake_id": intake1, "project_id": newProject, "kind": "support", "name": "  Support ", "key": "support",
		"description_md": "Ask us <b>anything</b>.", "handler_actor_ids": []string{testHumanID, reviewerID},
	}))
	created := env.lastEvent(t, "intake.created")
	if created.Subject.Kind != "intake" || created.Subject.ID != intake1 || created.Subject.ProjectID != newProject {
		t.Fatalf("event subject = %+v", created.Subject)
	}
	decodeResult(t, env.send(t, "createIntake", map[string]any{"intake_id": intake2, "project_id": otherProj, "kind": "security", "name": "Security reports", "key": "security"}))

	list := env.intakes(t, env.token)
	if len(list) != 2 || list[0].ID != intake2 || list[1].ID != intake1 {
		t.Fatalf("intakes = %+v", list)
	}
	support := list[1]
	handlers := slices.Sorted(slices.Values([]string{testHumanID, reviewerID}))
	if support.Name != "Support" || support.Key != "support" || support.Kind != "support" || support.DescriptionMD != "Ask us anything." ||
		!support.Accepting || !slices.Equal(support.HandlerActorIDs, handlers) || support.ReplyName != "workspace" ||
		support.RetentionDays != 730 || support.Version != 1 || support.ProjectID != newProject {
		t.Fatalf("support intake = %+v", support)
	}
	if sec := list[0]; sec.Kind != "security" || len(sec.HandlerActorIDs) != 0 || sec.ProjectID != otherProj {
		t.Fatalf("security intake = %+v", sec)
	}

	decodeResult(t, env.send(t, "updateIntake", map[string]any{"intake_id": intake1,
		"fields": map[string]any{"name": "Help", "key": "help", "accepting": false, "handler_actor_ids": []string{reviewerID}, "reply_name": "person", "retention_days": 365}}))
	updated := env.lastEvent(t, "intake.updated")
	var payload struct {
		Changes map[string]json.RawMessage `json:"changes"`
		Version int64                      `json:"version"`
	}
	if err := json.Unmarshal(updated.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	var accepting struct{ From, To bool }
	_ = json.Unmarshal(payload.Changes["accepting"], &accepting)
	if len(payload.Changes) != 6 || payload.Version != 2 || !accepting.From || accepting.To {
		t.Fatalf("payload = %s", updated.Payload)
	}
	help := env.intakes(t, env.token)[0]
	if help.ID != intake1 || help.Name != "Help" || help.Key != "help" || help.Accepting || !slices.Equal(help.HandlerActorIDs, []string{reviewerID}) ||
		help.ReplyName != "person" || help.RetentionDays != 365 || help.Version != 2 {
		t.Fatalf("after update = %+v", help)
	}
	// A change that changes nothing is applied without an event.
	seq := env.headSeq(t)
	decodeResult(t, env.send(t, "updateIntake", map[string]any{"intake_id": intake1, "fields": map[string]any{"name": "Help", "handler_actor_ids": []string{reviewerID}}}))
	if env.headSeq(t) != seq {
		t.Fatal("a no-op update wrote an event")
	}

	// The configuration lists them under their project.
	cfg := env.config(t, env.token)
	for _, p := range cfg.Projects {
		want := map[string]string{newProject: intake1, otherProj: intake2}[p.Project.ID]
		if want != "" && (len(p.Intakes) != 1 || p.Intakes[0].ID != want) {
			t.Fatalf("config intakes of %s = %+v", p.Project.Key, p.Intakes)
		}
	}

	decodeResult(t, env.send(t, "deleteIntake", map[string]any{"intake_id": intake2}))
	env.lastEvent(t, "intake.deleted")
	if list := env.intakes(t, env.token); len(list) != 1 || list[0].ID != intake1 {
		t.Fatalf("after delete = %+v", list)
	}
	if res := decodeResult(t, env.send(t, "deleteIntake", map[string]any{"intake_id": intake2})); res.Status != "applied" {
		t.Fatalf("second delete = %+v", res)
	}
	// The deleted intake's name and key are free again.
	decodeResult(t, env.send(t, "createIntake", map[string]any{"intake_id": intake3, "project_id": otherProj, "kind": "security", "name": "Security reports", "key": "security"}))
}

func TestIntakes_Rejections(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	env.asAdmin()
	decodeResult(t, env.send(t, "createIntake", map[string]any{"intake_id": intake1, "project_id": newProject, "kind": "support", "name": "Support", "key": "support"}))
	decodeResult(t, env.send(t, "createIntake", map[string]any{"intake_id": intake2, "project_id": newProject, "kind": "support", "name": "Sales", "key": "sales"}))
	const nobody = "0193a5e0-0000-7000-8000-00000000f996"

	tests := []struct {
		name     string
		mutation string
		args     map[string]any
		status   int
		reason   string
	}{
		{"blank name", "createIntake", map[string]any{"intake_id": intake3, "project_id": newProject, "kind": "support", "name": "  ", "key": "x"}, 400, "mutation.args_invalid"},
		{"key with capitals", "createIntake", map[string]any{"intake_id": intake3, "project_id": newProject, "kind": "support", "name": "X", "key": "Help"}, 400, "mutation.args_invalid"},
		{"key ending in a hyphen", "createIntake", map[string]any{"intake_id": intake3, "project_id": newProject, "kind": "support", "name": "X", "key": "help-"}, 400, "mutation.args_invalid"},
		{"unknown kind", "createIntake", map[string]any{"intake_id": intake3, "project_id": newProject, "kind": "sales", "name": "X", "key": "x"}, 400, "mutation.args_invalid"},
		{"retention too short", "createIntake", map[string]any{"intake_id": intake3, "project_id": newProject, "kind": "support", "name": "X", "key": "x", "retention_days": 7}, 400, "mutation.args_invalid"},
		{"name taken", "createIntake", map[string]any{"intake_id": intake3, "project_id": newProject, "kind": "support", "name": "SUPPORT", "key": "x"}, 422, "intake.name_taken"},
		{"key taken", "createIntake", map[string]any{"intake_id": intake3, "project_id": newProject, "kind": "support", "name": "X", "key": "sales"}, 422, "intake.key_taken"},
		{"unknown handler", "createIntake", map[string]any{"intake_id": intake3, "project_id": newProject, "kind": "support", "name": "X", "key": "x", "handler_actor_ids": []string{nobody}}, 422, "intake.handler_not_member"},
		{"unknown project", "createIntake", map[string]any{"intake_id": intake3, "project_id": "0193a5e0-0000-7000-8000-00000000f999", "kind": "support", "name": "X", "key": "x"}, 404, "project.not_found"},
		{"id taken", "createIntake", map[string]any{"intake_id": intake1, "project_id": newProject, "kind": "support", "name": "X", "key": "x"}, 400, "mutation.id_conflict"},
		{"rename onto another", "updateIntake", map[string]any{"intake_id": intake2, "fields": map[string]any{"name": "support"}}, 422, "intake.name_taken"},
		{"rekey onto another", "updateIntake", map[string]any{"intake_id": intake2, "fields": map[string]any{"key": "support"}}, 422, "intake.key_taken"},
		{"change the kind", "updateIntake", map[string]any{"intake_id": intake2, "fields": map[string]any{"kind": "security"}}, 400, "mutation.args_invalid"},
		{"no fields", "updateIntake", map[string]any{"intake_id": intake2, "fields": map[string]any{}}, 400, "mutation.args_invalid"},
		{"unknown intake", "updateIntake", map[string]any{"intake_id": intake3, "fields": map[string]any{"name": "X"}}, 404, "intake.not_found"},
		{"never existed", "deleteIntake", map[string]any{"intake_id": intake3}, 404, "intake.not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.send(t, tt.mutation, tt.args), tt.status, tt.reason)
		})
	}

	// A workspace has at most 50 intakes.
	ctx := t.Context()
	err := env.db.InTx(ctx, func(tx *store.Tx) error {
		for i := range 48 {
			id := fmt.Sprintf("0193a5e0-0000-7000-8000-%012d", 910000+i)
			if err := tx.InsertIntake(ctx, store.Intake{ID: id, ProjectID: newProject, Kind: "support", Name: fmt.Sprintf("I%d", i), Key: fmt.Sprintf("i%d", i),
				Accepting: true, ReplyName: "workspace", RetentionDays: 730, CreatedAt: env.clock.Now(), UpdatedAt: env.clock.Now()}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	assertProblem(t, env.send(t, "createIntake", map[string]any{"intake_id": intake3, "project_id": newProject, "kind": "support", "name": "One more", "key": "more"}), 422, "intake.limit_reached")

	// An archived project's intakes can't change.
	decodeResult(t, env.send(t, "archiveProject", map[string]any{"project_id": newProject}))
	assertProblem(t, env.send(t, "updateIntake", map[string]any{"intake_id": intake1, "fields": map[string]any{"accepting": false}}), 400, "project.archived")
}

func TestIntakes_Handlers(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	env.asAdmin()
	env.colleague(t)
	// Grace can't see the private project.
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": otherProj, "fields": map[string]any{"visibility": "private"}}))
	assertProblem(t, env.send(t, "createIntake", map[string]any{"intake_id": intake1, "project_id": otherProj, "kind": "security", "name": "Security", "key": "security",
		"handler_actor_ids": []string{reviewerID}}), 422, "intake.handler_cannot_see_project")
	decodeResult(t, env.send(t, "createIntake", map[string]any{"intake_id": intake1, "project_id": newProject, "kind": "support", "name": "Support", "key": "support",
		"handler_actor_ids": []string{reviewerID}}))

	// A guest can't handle an intake, but one who already does isn't
	// checked again when the list changes.
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "guest"}
	decodeResult(t, env.send(t, "updateIntake", map[string]any{"intake_id": intake1, "fields": map[string]any{"handler_actor_ids": []string{reviewerID, testHumanID}}}))
	assertProblem(t, env.send(t, "createIntake", map[string]any{"intake_id": intake2, "project_id": newProject, "kind": "support", "name": "Sales", "key": "sales",
		"handler_actor_ids": []string{reviewerID}}), 422, "intake.handler_cannot_see_project")
}

func TestIntakes_WhoSeesAndChanges(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	env.asAdmin()
	env.colleague(t)
	grace := env.issue(t, reviewerID, "", "projects:read", "projects:write", "items:read")
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": otherProj, "fields": map[string]any{"visibility": "private"}}))
	decodeResult(t, env.send(t, "createIntake", map[string]any{"intake_id": intake1, "project_id": newProject, "kind": "support", "name": "Support", "key": "support"}))
	decodeResult(t, env.send(t, "createIntake", map[string]any{"intake_id": intake2, "project_id": otherProj, "kind": "security", "name": "Security", "key": "security"}))

	// A member sees the intakes of the projects she can see, and their
	// events, but can't change them.
	if got := env.intakes(t, grace); len(got) != 1 || got[0].ID != intake1 {
		t.Fatalf("grace sees %+v", got)
	}
	if types := env.feedTypes(t, grace, intake1); fmt.Sprint(types) != "[intake.created]" {
		t.Fatalf("grace's feed = %v", types)
	}
	if types := env.feedTypes(t, grace, intake2); len(types) != 0 {
		t.Fatalf("grace's feed of the hidden project's intake = %v", types)
	}
	assertProblem(t, env.sendAs(t, grace, "updateIntake", map[string]any{"intake_id": intake1, "fields": map[string]any{"name": "X"}}), 403, "permission.denied")
	assertProblem(t, env.sendAs(t, grace, "updateIntake", map[string]any{"intake_id": intake2, "fields": map[string]any{"name": "X"}}), 404, "intake.not_found")
	assertProblem(t, env.sendAs(t, grace, "deleteIntake", map[string]any{"intake_id": intake1}), 403, "permission.denied")
	assertProblem(t, env.sendAs(t, grace, "createIntake", map[string]any{"intake_id": intake3, "project_id": newProject, "kind": "support", "name": "Mine", "key": "mine"}), 403, "permission.denied")

	// Guests see none.
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "guest"}
	decodeResult(t, env.send(t, "addProjectMember", map[string]any{"project_id": newProject, "actor_id": reviewerID}))
	if got := env.intakes(t, grace); len(got) != 0 {
		t.Fatalf("a guest sees %+v", got)
	}
	if types := env.feedTypes(t, grace, intake1); len(types) != 0 {
		t.Fatalf("a guest's feed = %v", types)
	}
	for _, p := range env.config(t, grace).Projects {
		if len(p.Intakes) != 0 {
			t.Fatalf("a guest's config lists %+v", p.Intakes)
		}
	}
}

func TestIntakes_AgentsNeedFullAutonomy(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	env.asAdmin()
	env.withAgentClient(t)
	agent := env.issue(t, testAgentID, testHumanID, "projects:read", "projects:write")
	create := map[string]any{"intake_id": intake1, "project_id": newProject, "kind": "support", "name": "Support", "key": "support"}
	env.setAutonomy(t, "auto_low_risk")
	assertProblem(t, env.sendAs(t, agent, "createIntake", create), 403, "permission.denied")
	env.setAutonomy(t, "auto")
	if res := decodeResult(t, env.sendAs(t, agent, "createIntake", create)); res.Status != "applied" {
		t.Fatalf("at autonomy auto = %+v", res)
	}
	if ev := env.lastEvent(t, "intake.created"); ev.ActorID != testAgentID || ev.OnBehalfOfID != testHumanID {
		t.Fatalf("intake.created by %s for %s", ev.ActorID, ev.OnBehalfOfID)
	}
}

func TestIntakes_ChangeSetRevert(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	env.asAdmin()
	decodeResult(t, env.send(t, "createIntake", map[string]any{"intake_id": intake1, "project_id": newProject, "kind": "support", "name": "Support", "key": "support",
		"description_md": "Write to us.", "handler_actor_ids": []string{testHumanID}, "retention_days": 90}))
	decodeResult(t, env.send(t, "createIntake", map[string]any{"intake_id": intake2, "project_id": newProject, "kind": "security", "name": "Security", "key": "security", "reply_name": "workspace"}))
	before := env.intakes(t, env.token)

	steps := []any{
		map[string]any{"name": "createIntake", "version": 1, "args": map[string]any{"intake_id": map[string]any{"$new": "i"}, "project_id": newProject, "kind": "support", "name": "Sales", "key": "sales"}},
		map[string]any{"name": "updateIntake", "version": 1, "args": map[string]any{"intake_id": intake1, "fields": map[string]any{"description_md": "", "accepting": false, "handler_actor_ids": []string{}}}},
		map[string]any{"name": "deleteIntake", "version": 1, "args": map[string]any{"intake_id": intake2}},
	}
	decodeResult(t, env.send(t, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "Intakes", "steps": steps}))
	version, _ := env.db.ConfigVersion(t.Context())
	decodeResult(t, env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetA, "expected_config_version": version}))
	if got := env.intakes(t, env.token); len(got) != 2 || got[0].Name != "Sales" || got[1].Accepting {
		t.Fatalf("after apply = %+v", got)
	}

	decodeResult(t, env.send(t, "revertChangeSet", map[string]any{"change_set_id": changeSetA, "revert_change_set_id": changeSetB, "title": "Undo"}))
	version, _ = env.db.ConfigVersion(t.Context())
	decodeResult(t, env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetB, "expected_config_version": version}))
	after := env.intakes(t, env.token)
	if len(after) != 2 {
		t.Fatalf("after revert = %+v", after)
	}
	for i := range after {
		b, a := before[i], after[i]
		if a.ID != b.ID || a.Kind != b.Kind || a.Name != b.Name || a.Key != b.Key || a.DescriptionMD != b.DescriptionMD || a.Accepting != b.Accepting ||
			!slices.Equal(a.HandlerActorIDs, b.HandlerActorIDs) || a.ReplyName != b.ReplyName || a.RetentionDays != b.RetentionDays {
			t.Fatalf("intake %d after revert = %+v, want %+v", i, a, b)
		}
	}
}
