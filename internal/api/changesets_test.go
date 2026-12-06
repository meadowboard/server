package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

const (
	changeSetA = "0193a5e0-0000-7000-8000-00000000c5e1"
	changeSetB = "0193a5e0-0000-7000-8000-00000000c5e2"
)

func (e *itemsEnv) changeSet(t *testing.T, token, id string) (wire.ChangeSet, int) {
	t.Helper()
	rec := e.get("/v1/change-sets/"+id, "Bearer "+token)
	var out struct {
		ChangeSet wire.ChangeSet `json:"change_set"`
	}
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return out.ChangeSet, rec.Code
}

func (e *itemsEnv) changeSetIDs(t *testing.T, token, query string) []string {
	t.Helper()
	rec := e.get("/v1/change-sets"+query, "Bearer "+token)
	var out changeSetListJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("list change sets = %d %s", rec.Code, rec.Body)
	}
	ids := []string{}
	for _, c := range out.ChangeSets {
		ids = append(ids, c.ID)
	}
	return ids
}

func labelSteps(alias any) []any {
	return []any{
		map[string]any{"name": "createLabel", "version": 1, "args": map[string]any{"label_id": alias, "project_id": newProject, "name": "Bug", "color": "red"}},
		map[string]any{"name": "updateLabel", "version": 1, "args": map[string]any{"label_id": alias, "fields": map[string]any{"name": "Defect"}}},
	}
}

func TestChangeSets_AgentDraftsWithAliases(t *testing.T) {
	env := newItemsEnv(t)
	env.withAgentClient(t, "config:propose")
	agent := env.issue(t, testAgentID, testHumanID, "config:propose")
	before, err := env.db.ConfigVersion(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	// An agent that may only propose can still draft: nothing changes yet.
	res := decodeResult(t, env.sendAs(t, agent, "createChangeSet", map[string]any{
		"change_set_id": changeSetA, "title": "  Track bugs ", "rationale_md": "Bugs need their own label.", "steps": labelSteps(map[string]any{"$new": "bug"}),
	}))
	if res.Status != "applied" {
		t.Fatalf("result = %+v", res)
	}
	if after, _ := env.db.ConfigVersion(t.Context()); after != before {
		t.Fatalf("drafting changed the configuration version from %d to %d", before, after)
	}
	if labels := env.workflow(t).Labels; len(labels) != 0 {
		t.Fatalf("drafting created labels: %+v", labels)
	}

	// The person the agent drafted for sees it.
	cs, code := env.changeSet(t, env.token, changeSetA)
	if code != http.StatusOK {
		t.Fatalf("principal get = %d", code)
	}
	id := cs.Aliases["bug"]
	if !isUUID(id) || len(cs.Aliases) != 1 {
		t.Fatalf("aliases = %v", cs.Aliases)
	}
	var steps []struct {
		Name string
		Args struct {
			LabelID string `json:"label_id"`
		}
	}
	if err := json.Unmarshal(cs.Steps, &steps); err != nil {
		t.Fatal(err)
	}
	if cs.Title != "Track bugs" || cs.Status != "open" || cs.AuthorActorID != testAgentID || cs.OnBehalfOfActorID == nil || *cs.OnBehalfOfActorID != testHumanID ||
		len(steps) != 2 || steps[0].Args.LabelID != id || steps[1].Args.LabelID != id || cs.Version != 1 {
		t.Fatalf("change set = %+v, steps %+v", cs, steps)
	}
	ev := env.lastEvent(t, "change_set.created")
	if ev.Subject.Kind != "change_set" || ev.Subject.ID != changeSetA || ev.ActorID != testAgentID {
		t.Fatalf("event = %+v", ev)
	}
	// The author sees it too, and its event.
	if _, code := env.changeSet(t, agent, changeSetA); code != http.StatusOK {
		t.Fatalf("author get = %d", code)
	}
	if got := env.feedTypes(t, agent, changeSetA); len(got) != 1 || got[0] != "change_set.created" {
		t.Fatalf("author feed = %v", got)
	}
}

func TestChangeSets_RejectsInvalidSteps(t *testing.T) {
	env := newItemsEnv(t)
	step := func(name string, args map[string]any) map[string]any {
		return map[string]any{"name": name, "version": 1, "args": args}
	}
	label := map[string]any{"label_id": map[string]any{"$new": "x"}, "project_id": newProject, "name": "Bug", "color": "red"}
	tests := []struct {
		name   string
		steps  []any
		reason string
		detail string
	}{
		{"an item mutation", []any{step("createLabel", label), step("createItem", map[string]any{"item_id": "0193a5e0-0000-7000-8000-00000000c5e9", "project_id": newProject, "title": "x"})}, "mutation.unknown", "/steps/1/name"},
		{"an unknown mutation", []any{step("rebuildEverything", map[string]any{})}, "mutation.unknown", "/steps/0/name"},
		{"an unsupported version", []any{map[string]any{"name": "createLabel", "version": 9, "args": label}}, "mutation.version_unsupported", "/steps/0/version"},
		{"a malformed placeholder", []any{step("createLabel", map[string]any{"label_id": map[string]any{"$new": "x", "y": 1}, "project_id": newProject, "name": "Bug", "color": "red"})}, "mutation.args_invalid", "/steps/0/args/label_id"},
		{"args that don't match", []any{step("createLabel", map[string]any{"label_id": map[string]any{"$new": "x"}, "project_id": newProject, "name": "Bug", "colour": "red"})}, "mutation.args_invalid", "/steps/0/args"},
		{"no steps", []any{}, "mutation.args_invalid", "/steps"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := env.send(t, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "x", "steps": tt.steps})
			var p Problem
			_ = json.Unmarshal(rec.Body.Bytes(), &p)
			if p.ReasonKey != tt.reason || len(p.Detail) < len(tt.detail) || p.Detail[:len(tt.detail)] != tt.detail {
				t.Fatalf("got %d %s %q, want %s at %s", rec.Code, p.ReasonKey, p.Detail, tt.reason, tt.detail)
			}
		})
	}
	if _, code := env.changeSet(t, env.token, changeSetA); code != http.StatusNotFound {
		t.Fatalf("a rejected change set was stored: %d", code)
	}
}

func TestChangeSets_VisibleToAuthorAndAdmins(t *testing.T) {
	env := newItemsEnv(t)
	env.colleague(t) // Grace, a member
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}
	grace := env.issue(t, reviewerID, "", "config:propose")
	decodeResult(t, env.send(t, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "Owner's", "steps": labelSteps(map[string]any{"$new": "a"})}))
	decodeResult(t, env.sendAs(t, grace, "createChangeSet", map[string]any{"change_set_id": changeSetB, "title": "Grace's", "steps": labelSteps(map[string]any{"$new": "b"})}))

	if got := env.changeSetIDs(t, env.token, ""); len(got) != 2 || got[0] != changeSetB || got[1] != changeSetA {
		t.Fatalf("owner sees %v", got)
	}
	if got := env.changeSetIDs(t, grace, "?status=open"); len(got) != 1 || got[0] != changeSetB {
		t.Fatalf("Grace sees %v", got)
	}
	if got := env.changeSetIDs(t, grace, "?status=applied"); len(got) != 0 {
		t.Fatalf("Grace sees applied %v", got)
	}
	if _, code := env.changeSet(t, grace, changeSetA); code != http.StatusNotFound {
		t.Fatalf("Grace gets the owner's change set: %d", code)
	}
	assertProblem(t, env.get("/v1/change-sets/"+changeSetA, "Bearer "+grace), http.StatusNotFound, "change_set.not_found")
	if got := env.feedTypes(t, grace, changeSetA); len(got) != 0 {
		t.Fatalf("Grace's feed has the owner's change set: %v", got)
	}
	if got := env.feedTypes(t, env.token, changeSetB); len(got) != 1 {
		t.Fatalf("the owner's feed misses Grace's change set: %v", got)
	}
	// Reading needs config:propose or projects:write.
	reader := env.issue(t, reviewerID, "", "projects:read", "items:read")
	assertProblem(t, env.get("/v1/change-sets", "Bearer "+reader), http.StatusForbidden, "permission.scope_missing")
	if got := env.feedTypes(t, reader, changeSetB); len(got) != 0 {
		t.Fatalf("a token without the scope gets change set events: %v", got)
	}
	// Drafting needs config:propose.
	assertProblem(t, env.sendAs(t, reader, "createChangeSet", map[string]any{"change_set_id": "0193a5e0-0000-7000-8000-00000000c5e3", "title": "x", "steps": labelSteps(map[string]any{"$new": "c"})}), http.StatusForbidden, "permission.scope_missing")
}

func TestChangeSets_UpdateAndDiscard(t *testing.T) {
	env := newItemsEnv(t)
	env.withAgentClient(t, "config:propose")
	agent := env.issue(t, testAgentID, testHumanID, "config:propose")
	decodeResult(t, env.sendAs(t, agent, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "Track bugs", "steps": labelSteps(map[string]any{"$new": "bug"})}))
	first, _ := env.changeSet(t, agent, changeSetA)
	bug := first.Aliases["bug"]

	// New steps keep the ids of known aliases and add new ones.
	steps := append(labelSteps(map[string]any{"$new": "bug"}), map[string]any{"name": "createLabel", "version": 1,
		"args": map[string]any{"label_id": map[string]any{"$new": "chore"}, "project_id": newProject, "name": "Chore", "color": "gray"}})
	decodeResult(t, env.sendAs(t, agent, "updateChangeSet", map[string]any{"change_set_id": changeSetA, "fields": map[string]any{"title": "Track work", "rationale_md": "Why", "steps": steps}}))
	cs, _ := env.changeSet(t, agent, changeSetA)
	if cs.Title != "Track work" || cs.RationaleMD == nil || *cs.RationaleMD != "Why" || cs.Version != 2 || cs.Aliases["bug"] != bug || !isUUID(cs.Aliases["chore"]) || cs.Aliases["chore"] == bug {
		t.Fatalf("after update = %+v", cs)
	}
	if got := env.feedTypes(t, agent, changeSetA); len(got) != 2 || got[1] != "change_set.updated" {
		t.Fatalf("feed = %v", got)
	}
	// The same change again changes nothing and emits nothing.
	decodeResult(t, env.sendAs(t, agent, "updateChangeSet", map[string]any{"change_set_id": changeSetA, "fields": map[string]any{"title": "Track work", "steps": steps}}))
	if again, _ := env.changeSet(t, agent, changeSetA); again.Version != 2 {
		t.Fatalf("a no-op update bumped the version to %d", again.Version)
	}
	// Step errors point into fields.
	rec := env.sendAs(t, agent, "updateChangeSet", map[string]any{"change_set_id": changeSetA, "fields": map[string]any{"steps": []any{map[string]any{"name": "createItem", "version": 1, "args": map[string]any{}}}}})
	var p Problem
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	if p.ReasonKey != "mutation.unknown" || p.Detail != "/fields/steps/0/name" {
		t.Fatalf("bad step = %d %+v", rec.Code, p)
	}
	// Clearing the rationale.
	decodeResult(t, env.sendAs(t, agent, "updateChangeSet", map[string]any{"change_set_id": changeSetA, "fields": map[string]any{"rationale_md": nil}}))
	if cs, _ := env.changeSet(t, agent, changeSetA); cs.RationaleMD != nil {
		t.Fatalf("rationale = %q", *cs.RationaleMD)
	}

	// Someone who can't see it can't change it.
	env.colleague(t)
	grace := env.issue(t, reviewerID, "", "config:propose")
	assertProblem(t, env.sendAs(t, grace, "discardChangeSet", map[string]any{"change_set_id": changeSetA}), http.StatusNotFound, "change_set.not_found")

	// The person the agent drafted for may discard it; then it is closed.
	decodeResult(t, env.send(t, "discardChangeSet", map[string]any{"change_set_id": changeSetA}))
	if cs, _ := env.changeSet(t, agent, changeSetA); cs.Status != "discarded" {
		t.Fatalf("status = %s", cs.Status)
	}
	if got := env.feedTypes(t, agent, changeSetA); got[len(got)-1] != "change_set.discarded" {
		t.Fatalf("feed = %v", got)
	}
	assertProblem(t, env.sendAs(t, agent, "discardChangeSet", map[string]any{"change_set_id": changeSetA}), http.StatusUnprocessableEntity, "change_set.not_open")
	assertProblem(t, env.sendAs(t, agent, "updateChangeSet", map[string]any{"change_set_id": changeSetA, "fields": map[string]any{"title": "x"}}), http.StatusUnprocessableEntity, "change_set.not_open")
}
