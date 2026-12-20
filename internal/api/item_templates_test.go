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
	template1 = "0193a5e0-0000-7000-8000-00000000fa01"
	template2 = "0193a5e0-0000-7000-8000-00000000fa02"
	template3 = "0193a5e0-0000-7000-8000-00000000fa03"
)

func (e *itemsEnv) templates(t *testing.T, project string) []wire.ItemTemplate {
	t.Helper()
	var out struct {
		Templates []wire.ItemTemplate `json:"templates"`
	}
	if code := e.getJSON(t, "/v1/projects/"+project+"/templates", e.token, &out); code != http.StatusOK {
		t.Fatalf("templates: status %d", code)
	}
	return out.Templates
}

func TestItemTemplates_CreateListUpdateDelete(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	decodeResult(t, env.send(t, "createItemTemplate", map[string]any{
		"item_template_id": template1, "project_id": newProject, "name": "  Bug report ", "title": "Bug: ",
		"body_md": "## Steps\n\n<b>1.</b>", "priority": 2, "estimate": 3, "label_ids": []string{labelBug},
	}))
	created := env.lastEvent(t, "item_template.created")
	if created.Subject.Kind != "item_template" || created.Subject.ID != template1 || created.Subject.ProjectID != newProject {
		t.Fatalf("event subject = %+v", created.Subject)
	}
	decodeResult(t, env.send(t, "createItemTemplate", map[string]any{"item_template_id": template2, "project_id": newProject, "name": "Admin task"}))

	list := env.templates(t, newProject)
	if len(list) != 2 || list[0].ID != template2 || list[1].ID != template1 {
		t.Fatalf("templates = %+v", list)
	}
	bug := list[1]
	if bug.Name != "Bug report" || bug.Title != "Bug:" || bug.BodyMD != "## Steps\n\n1." || bug.Priority != 2 || bug.Estimate == nil ||
		*bug.Estimate != 3 || !slices.Equal(bug.LabelIDs, []string{labelBug}) || bug.Version != 1 || bug.ProjectID != newProject {
		t.Fatalf("bug template = %+v", bug)
	}
	if plain := list[0]; plain.Title != "" || plain.BodyMD != "" || plain.Priority != 0 || plain.Estimate != nil || len(plain.LabelIDs) != 0 {
		t.Fatalf("defaults = %+v", plain)
	}

	decodeResult(t, env.send(t, "updateItemTemplate", map[string]any{"item_template_id": template1,
		"fields": map[string]any{"name": "Bug", "estimate": nil, "label_ids": []string{}, "priority": 2}}))
	updated := env.lastEvent(t, "item_template.updated")
	var payload struct {
		Changes map[string]json.RawMessage `json:"changes"`
		Version int64                      `json:"version"`
	}
	if err := json.Unmarshal(updated.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Changes) != 3 || payload.Changes["name"] == nil || payload.Changes["estimate"] == nil || payload.Changes["label_ids"] == nil || payload.Version != 2 {
		t.Fatalf("payload = %s", updated.Payload)
	}
	bug = env.templates(t, newProject)[1]
	if bug.ID != template1 || bug.Name != "Bug" || bug.Estimate != nil || len(bug.LabelIDs) != 0 || bug.Version != 2 {
		t.Fatalf("after update = %+v", bug)
	}
	// A change that changes nothing is applied without an event.
	seq := env.headSeq(t)
	decodeResult(t, env.send(t, "updateItemTemplate", map[string]any{"item_template_id": template1, "fields": map[string]any{"name": "Bug"}}))
	if env.headSeq(t) != seq {
		t.Fatal("a no-op update wrote an event")
	}

	// The configuration lists them under their project.
	cfg := env.config(t, env.token)
	for _, p := range cfg.Projects {
		if p.Project.ID == newProject && len(p.ItemTemplates) != 2 {
			t.Fatalf("config templates = %+v", p.ItemTemplates)
		}
	}

	decodeResult(t, env.send(t, "deleteItemTemplate", map[string]any{"item_template_id": template2}))
	env.lastEvent(t, "item_template.deleted")
	if list := env.templates(t, newProject); len(list) != 1 || list[0].ID != template1 {
		t.Fatalf("after delete = %+v", list)
	}
	if res := decodeResult(t, env.send(t, "deleteItemTemplate", map[string]any{"item_template_id": template2})); res.Status != "applied" {
		t.Fatalf("second delete = %+v", res)
	}

	// Deleting a label removes it from the templates that give it.
	decodeResult(t, env.send(t, "updateItemTemplate", map[string]any{"item_template_id": template1, "fields": map[string]any{"label_ids": []string{labelBug}}}))
	decodeResult(t, env.send(t, "deleteLabel", map[string]any{"label_id": labelBug}))
	if list := env.templates(t, newProject); len(list) != 1 || len(list[0].LabelIDs) != 0 {
		t.Fatalf("templates after deleting the label = %+v", list)
	}

	assertProblem(t, env.get("/v1/projects/0193a5e0-0000-7000-8000-00000000f999/templates", "Bearer "+env.token), http.StatusNotFound, "project.not_found")
	assertProblem(t, env.get("/v1/projects/not-a-uuid/templates", "Bearer "+env.token), http.StatusNotFound, "project.not_found")
}

func TestItemTemplates_Rejections(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	decodeResult(t, env.send(t, "createItemTemplate", map[string]any{"item_template_id": template1, "project_id": newProject, "name": "Bug"}))
	decodeResult(t, env.send(t, "createItemTemplate", map[string]any{"item_template_id": template2, "project_id": newProject, "name": "Task"}))

	tests := []struct {
		name     string
		mutation string
		args     map[string]any
		status   int
		reason   string
	}{
		{"blank name", "createItemTemplate", map[string]any{"item_template_id": template3, "project_id": newProject, "name": "  "}, 400, "mutation.args_invalid"},
		{"priority out of range", "createItemTemplate", map[string]any{"item_template_id": template3, "project_id": newProject, "name": "X", "priority": 5}, 400, "mutation.args_invalid"},
		{"name taken", "createItemTemplate", map[string]any{"item_template_id": template3, "project_id": newProject, "name": "bug"}, 422, "item_template.name_taken"},
		{"label of another project", "createItemTemplate", map[string]any{"item_template_id": template3, "project_id": newProject, "name": "X", "label_ids": []string{labelOther}}, 422, "label.not_in_project"},
		{"unknown project", "createItemTemplate", map[string]any{"item_template_id": template3, "project_id": "0193a5e0-0000-7000-8000-00000000f999", "name": "X"}, 404, "project.not_found"},
		{"id taken", "createItemTemplate", map[string]any{"item_template_id": template1, "project_id": newProject, "name": "X"}, 400, "mutation.id_conflict"},
		{"rename onto another", "updateItemTemplate", map[string]any{"item_template_id": template2, "fields": map[string]any{"name": "BUG"}}, 422, "item_template.name_taken"},
		{"no fields", "updateItemTemplate", map[string]any{"item_template_id": template2, "fields": map[string]any{}}, 400, "mutation.args_invalid"},
		{"unknown template", "updateItemTemplate", map[string]any{"item_template_id": template3, "fields": map[string]any{"name": "X"}}, 404, "item_template.not_found"},
		{"never existed", "deleteItemTemplate", map[string]any{"item_template_id": template3}, 404, "item_template.not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.send(t, tt.mutation, tt.args), tt.status, tt.reason)
		})
	}

	// A project has at most 100 templates.
	ctx := t.Context()
	err := env.db.InTx(ctx, func(tx *store.Tx) error {
		for i := range 98 {
			id := fmt.Sprintf("0193a5e0-0000-7000-8000-%012d", 900000+i)
			if err := tx.InsertItemTemplate(ctx, store.ItemTemplate{ID: id, ProjectID: newProject, Name: fmt.Sprintf("T%d", i), CreatedAt: env.clock.Now(), UpdatedAt: env.clock.Now()}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	assertProblem(t, env.send(t, "createItemTemplate", map[string]any{"item_template_id": template3, "project_id": newProject, "name": "One more"}), 422, "item_template.limit_reached")

	// An archived project's templates can't change.
	decodeResult(t, env.send(t, "archiveProject", map[string]any{"project_id": newProject}))
	assertProblem(t, env.send(t, "updateItemTemplate", map[string]any{"item_template_id": template1, "fields": map[string]any{"title": "x"}}), 400, "project.archived")
}

func TestItemTemplates_ChangeSetRevert(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}
	decodeResult(t, env.send(t, "createItemTemplate", map[string]any{"item_template_id": template1, "project_id": newProject, "name": "Bug",
		"title": "Bug:", "priority": 2, "estimate": 5, "label_ids": []string{labelBug}}))
	decodeResult(t, env.send(t, "createItemTemplate", map[string]any{"item_template_id": template2, "project_id": newProject, "name": "Task", "body_md": "- [ ] Do it"}))
	before := env.templates(t, newProject)

	steps := []any{
		map[string]any{"name": "createItemTemplate", "version": 1, "args": map[string]any{"item_template_id": map[string]any{"$new": "t"}, "project_id": newProject, "name": "Spike"}},
		map[string]any{"name": "updateItemTemplate", "version": 1, "args": map[string]any{"item_template_id": template1, "fields": map[string]any{"title": "Defect:", "estimate": nil, "label_ids": []string{}}}},
		map[string]any{"name": "deleteItemTemplate", "version": 1, "args": map[string]any{"item_template_id": template2}},
	}
	decodeResult(t, env.send(t, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "Templates", "steps": steps}))
	version, _ := env.db.ConfigVersion(t.Context())
	decodeResult(t, env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetA, "expected_config_version": version}))
	// Applying a change set is one configuration change.
	if after, _ := env.db.ConfigVersion(t.Context()); after != version+1 {
		t.Fatalf("config version %d, want %d", after, version+1)
	}
	if names := templateNames(env.templates(t, newProject)); fmt.Sprint(names) != "[Bug Spike]" {
		t.Fatalf("after apply = %v", names)
	}

	decodeResult(t, env.send(t, "revertChangeSet", map[string]any{"change_set_id": changeSetA, "revert_change_set_id": changeSetB, "title": "Undo"}))
	version, _ = env.db.ConfigVersion(t.Context())
	decodeResult(t, env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetB, "expected_config_version": version}))
	after := env.templates(t, newProject)
	if len(after) != 2 {
		t.Fatalf("after revert = %+v", after)
	}
	for i := range after {
		b, a := before[i], after[i]
		if a.ID != b.ID || a.Name != b.Name || a.Title != b.Title || a.BodyMD != b.BodyMD || a.Priority != b.Priority ||
			!sameEstimate(a.Estimate, b.Estimate) ||
			!slices.Equal(a.LabelIDs, b.LabelIDs) {
			t.Fatalf("template %d after revert = %+v, want %+v", i, a, b)
		}
	}
}

func sameEstimate(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func templateNames(ts []wire.ItemTemplate) []string {
	out := []string{}
	for _, t := range ts {
		out = append(out, t.Name)
	}
	return out
}

func TestItemTemplates_Status(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	decodeResult(t, env.send(t, "createStatus", map[string]any{"status_id": statusReview, "project_id": newProject, "name": "Review", "category": "in_progress"}))
	decodeResult(t, env.send(t, "createItemTemplate", map[string]any{
		"item_template_id": template1, "project_id": newProject, "name": "Review request", "status_id": statusReview,
	}))
	decodeResult(t, env.send(t, "createItemTemplate", map[string]any{"item_template_id": template2, "project_id": newProject, "name": "Plain"}))
	byID := func() map[string]wire.ItemTemplate {
		out := map[string]wire.ItemTemplate{}
		for _, tpl := range env.templates(t, newProject) {
			out[tpl.ID] = tpl
		}
		return out
	}
	got := byID()
	if s := got[template1].StatusID; s == nil || *s != statusReview {
		t.Fatalf("template status = %v", s)
	}
	if got[template2].StatusID != nil {
		t.Fatalf("plain template status = %v", *got[template2].StatusID)
	}

	// Change it, and the event reports the change.
	todo := env.statuses["todo"]
	decodeResult(t, env.send(t, "updateItemTemplate", map[string]any{"item_template_id": template2, "fields": map[string]any{"status_id": todo}}))
	ev := env.lastEvent(t, "item_template.updated")
	var p struct {
		Changes map[string]struct {
			From *string `json:"from"`
			To   *string `json:"to"`
		} `json:"changes"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	if c, ok := p.Changes["status_id"]; !ok || len(p.Changes) != 1 || c.From != nil || c.To == nil || *c.To != todo {
		t.Fatalf("payload = %s", ev.Payload)
	}
	// Setting the same status again changes nothing; null clears it.
	if res := decodeResult(t, env.send(t, "updateItemTemplate", map[string]any{"item_template_id": template2, "fields": map[string]any{"status_id": todo}})); res.Status != "applied" {
		t.Fatalf("same status = %+v", res)
	}
	decodeResult(t, env.send(t, "updateItemTemplate", map[string]any{"item_template_id": template2, "fields": map[string]any{"status_id": nil}}))
	if got := byID()[template2]; got.StatusID != nil || got.Version != 3 {
		t.Fatalf("cleared template = %+v", got)
	}

	// A status of another project, or one that doesn't exist, is rejected.
	var other projectDetailJSON
	env.getJSON(t, "/v1/projects/"+otherProj, env.token, &other)
	foreign := other.Statuses[0].ID
	assertProblem(t, env.send(t, "createItemTemplate", map[string]any{"item_template_id": template3, "project_id": newProject, "name": "X", "status_id": foreign}), 422, "status.not_in_project")
	assertProblem(t, env.send(t, "updateItemTemplate", map[string]any{"item_template_id": template1, "fields": map[string]any{"status_id": "0193a5e0-0000-7000-8000-00000000f7ff"}}), 422, "status.not_in_project")

	// Deleting the status clears it from the template.
	decodeResult(t, env.send(t, "deleteStatus", map[string]any{"status_id": statusReview, "replacement_status_id": env.statuses["in_progress"]}))
	if got := byID()[template1]; got.StatusID != nil {
		t.Fatalf("template status after delete = %v", *got.StatusID)
	}
}

func TestItemTemplates_Assignee(t *testing.T) {
	env := newItemsEnv(t)
	env.colleague(t)
	decodeResult(t, env.send(t, "createItemTemplate", map[string]any{
		"item_template_id": template1, "project_id": newProject, "name": "Agent task", "assignee_actor_id": reviewerID,
	}))
	tpl := env.templates(t, newProject)
	if len(tpl) != 1 || tpl[0].AssigneeActorID == nil || *tpl[0].AssigneeActorID != reviewerID {
		t.Fatalf("templates = %+v", tpl)
	}

	decodeResult(t, env.send(t, "updateItemTemplate", map[string]any{"item_template_id": template1, "fields": map[string]any{"assignee_actor_id": testHumanID}}))
	ev := env.lastEvent(t, "item_template.updated")
	var p struct {
		Changes map[string]struct {
			From *string `json:"from"`
			To   *string `json:"to"`
		} `json:"changes"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	if c, ok := p.Changes["assignee_actor_id"]; !ok || len(p.Changes) != 1 || c.From == nil || *c.From != reviewerID || c.To == nil || *c.To != testHumanID {
		t.Fatalf("payload = %s", ev.Payload)
	}
	decodeResult(t, env.send(t, "updateItemTemplate", map[string]any{"item_template_id": template1, "fields": map[string]any{"assignee_actor_id": nil}}))
	if tpl := env.templates(t, newProject); tpl[0].AssigneeActorID != nil || tpl[0].Version != 3 {
		t.Fatalf("cleared template = %+v", tpl[0])
	}

	const nobody = "0193a5e0-0000-7000-8000-00000000f996"
	assertProblem(t, env.send(t, "createItemTemplate", map[string]any{"item_template_id": template2, "project_id": newProject, "name": "X", "assignee_actor_id": nobody}), 422, "assignee.not_member")
	assertProblem(t, env.send(t, "updateItemTemplate", map[string]any{"item_template_id": template1, "fields": map[string]any{"assignee_actor_id": nobody}}), 422, "assignee.not_member")
}
