package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/meadowboard/server/internal/mutate"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
)

const (
	automationA = "0193a5e0-0000-7000-8000-00000000a701"
	automationB = "0193a5e0-0000-7000-8000-00000000a702"
	autoLabel   = "0193a5e0-0000-7000-8000-00000000a7a1"
)

// automationArgs returns createAutomation args for the WEB project that
// move a commented item to its done status.
func (e *proposalsEnv) automationArgs(id string) map[string]any {
	return map[string]any{"automation_id": id, "project_id": newProject, "name": "  Close on reply ",
		"trigger": map[string]any{"event": "comment.created", "filter": map[string]any{"field": "assignee", "op": "not_in", "value": []any{"@me"}}},
		"actions": []any{
			map[string]any{"name": "setStatus", "version": 1, "args": map[string]any{"item_id": "@item", "status_id": e.statuses["done"]}},
			map[string]any{"name": "assign", "version": 1, "args": map[string]any{"item_id": "@item", "assignee_actor_id": "@actor"}},
		}}
}

func wantRejectedAt(t *testing.T, res mutate.Result, reason, detail string) {
	t.Helper()
	if res.Status != "rejected" || res.ReasonKey != reason || res.Detail != detail {
		t.Fatalf("result = %+v, want %s at %q", res, reason, detail)
	}
}

func (e *proposalsEnv) countEvents(t *testing.T, eventType string) int {
	t.Helper()
	events, err := e.db.EventsAfter(context.Background(), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ev := range events {
		if ev.Type == eventType {
			n++
		}
	}
	return n
}

func TestAutomations_Create(t *testing.T) {
	env := newProposalsEnv(t)
	actorsBefore := env.countEvents(t, "actor.created")
	wantApplied(t, env.asSession(t, testHumanID, "admin", "createAutomation", env.automationArgs(automationA)))

	created := env.lastEvent(t, "automation.created")
	var payload struct {
		Automation struct {
			Name           string          `json:"name"`
			Enabled        bool            `json:"enabled"`
			RunAsActorID   string          `json:"run_as_actor_id"`
			Version        int64           `json:"version"`
			DisabledReason *string         `json:"disabled_reason"`
			Trigger        json.RawMessage `json:"trigger"`
		} `json:"automation"`
	}
	if err := json.Unmarshal(created.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	au := payload.Automation
	if au.Name != "Close on reply" || !au.Enabled || au.RunAsActorID != testHumanID || au.Version != 1 || au.DisabledReason != nil ||
		created.ActorID != testHumanID || created.Subject.Kind != "automation" || created.Subject.ProjectID != newProject {
		t.Fatalf("automation.created = %+v, %s", created, created.Payload)
	}

	// The person got their Automations agent, once.
	agent, err := env.db.BuiltinAgent(t.Context(), testHumanID, "automations")
	if err != nil {
		t.Fatal(err)
	}
	if agent.DisplayName != "msg:automation.agent_name" || agent.AutonomyLevel != "auto" ||
		!slices.Equal(agent.GrantedScopes, []string{"comments:read", "comments:write", "items:read", "items:write"}) {
		t.Fatalf("agent = %+v", agent)
	}
	actorCreated := env.lastEvent(t, "actor.created")
	if actorCreated.ActorID != testHumanID || actorCreated.Mutation == nil || actorCreated.Mutation.Name != "createAutomation" {
		t.Fatalf("actor.created = %+v", actorCreated)
	}
	args := env.automationArgs(automationB)
	args["enabled"] = false
	wantApplied(t, env.asSession(t, testHumanID, "owner", "createAutomation", args))
	if n := env.countEvents(t, "actor.created"); n != actorsBefore+1 {
		t.Fatalf("%d agents created, want 1", n-actorsBefore)
	}

	cfg := env.config(t, env.token)
	if len(cfg.Automations) != 2 || cfg.Automations[1].Enabled || cfg.Automations[0].RunAsActorID != testHumanID {
		t.Fatalf("config automations = %+v", cfg.Automations)
	}
	// It can't be submitted twice with the same id.
	res := env.asSession(t, testHumanID, "admin", "createAutomation", env.automationArgs(automationA))
	wantRejectedAt(t, res, "mutation.id_conflict", "/automation_id")
}

func TestAutomations_Validation(t *testing.T) {
	env := newProposalsEnv(t)
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}
	decodeResult(t, env.send(t, "createLabel", map[string]any{"label_id": autoLabel, "project_id": newProject, "name": "Bug", "color": "red"}))
	decodeResult(t, env.send(t, "createField", map[string]any{"field_id": "0193a5e0-0000-7000-8000-00000000a7f1", "project_id": newProject,
		"key": "owner", "name": "Owner", "type": "actor"}))
	decodeResult(t, env.send(t, "createField", map[string]any{"field_id": "0193a5e0-0000-7000-8000-00000000a7f2", "key": "severity",
		"name": "Severity", "type": "select", "options": []any{map[string]any{"id": "0193a5e0-0000-7000-8000-00000000a7c1", "name": "High", "color": "red"}}}))
	action := func(name string, args map[string]any) []any {
		args["item_id"] = "@item"
		return []any{map[string]any{"name": name, "version": 1, "args": args}}
	}
	for _, tc := range []struct {
		name           string
		change         func(map[string]any)
		reason, detail string
	}{
		{"valid label and fields", func(a map[string]any) {
			a["actions"] = append(append(action("addLabel", map[string]any{"label_id": autoLabel}),
				action("setCustomFieldValue", map[string]any{"app": "workspace", "key": "owner", "value": "@actor"})...),
				action("setCustomFieldValue", map[string]any{"app": "workspace", "key": "severity", "value": "0193a5e0-0000-7000-8000-00000000a7c1"})...)
		}, "", ""},
		{"empty name", func(a map[string]any) { a["name"] = " " }, "mutation.args_invalid", "/name"},
		{"changed without item.updated", func(a map[string]any) { a["trigger"] = map[string]any{"event": "comment.created", "changed": "status"} }, "mutation.args_invalid", "/trigger/changed"},
		{"bad filter", func(a map[string]any) {
			a["trigger"] = map[string]any{"event": "item.updated", "filter": map[string]any{"field": "due_on", "op": "in", "value": []any{"soon"}}}
		}, "filter.invalid", "/trigger/filter"},
		{"no actions", func(a map[string]any) { a["actions"] = []any{} }, "mutation.args_invalid", "/actions"},
		{"another item", func(a map[string]any) {
			a["actions"] = []any{map[string]any{"name": "addLabel", "version": 1, "args": map[string]any{"item_id": testItem1, "label_id": autoLabel}}}
		}, "automation.action_invalid", "/actions/0/args/item_id"},
		{"@actor as a label", func(a map[string]any) { a["actions"] = action("addLabel", map[string]any{"label_id": "@actor"}) }, "automation.action_invalid", "/actions/0/args/label_id"},
		{"args of another mutation", func(a map[string]any) { a["actions"] = action("setStatus", map[string]any{"label_id": autoLabel}) }, "automation.action_invalid", "/actions/0/args/status_id"},
		{"unsupported version", func(a map[string]any) {
			a["actions"] = []any{map[string]any{"name": "addLabel", "version": 9, "args": map[string]any{"item_id": "@item", "label_id": autoLabel}}}
		}, "automation.action_invalid", "/actions/0/version"},
		{"unknown status", func(a map[string]any) { a["actions"] = action("setStatus", map[string]any{"status_id": testItem1}) }, "automation.action_invalid", "/actions/0/args/status_id"},
		{"unknown actor", func(a map[string]any) {
			a["actions"] = action("assign", map[string]any{"assignee_actor_id": testItem1})
		}, "automation.action_invalid", "/actions/0/args/assignee_actor_id"},
		{"unknown field", func(a map[string]any) {
			a["actions"] = action("setCustomFieldValue", map[string]any{"app": "workspace", "key": "budget", "value": 1})
		}, "automation.action_invalid", "/actions/0/args/key"},
		{"@actor in a select field", func(a map[string]any) {
			a["actions"] = action("setCustomFieldValue", map[string]any{"app": "workspace", "key": "severity", "value": "@actor"})
		}, "automation.action_invalid", "/actions/0/args/value"},
		{"unknown option", func(a map[string]any) {
			a["actions"] = action("setCustomFieldValue", map[string]any{"app": "workspace", "key": "severity", "value": testItem1})
		}, "automation.action_invalid", "/actions/0/args/value"},
		{"a status in a workspace-wide automation", func(a map[string]any) { delete(a, "project_id") }, "automation.action_invalid", "/actions/0/args/status_id"},
		{"a project field in a workspace-wide automation", func(a map[string]any) {
			delete(a, "project_id")
			a["actions"] = action("setCustomFieldValue", map[string]any{"app": "workspace", "key": "owner", "value": "@actor"})
		}, "automation.action_invalid", "/actions/0/args/key"},
		{"unknown project", func(a map[string]any) { a["project_id"] = testItem1 }, "project.not_found", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env.n++
			args := env.automationArgs(mutationID(8000 + env.n))
			tc.change(args)
			res := env.asSession(t, testHumanID, "admin", "createAutomation", args)
			if tc.reason == "" {
				wantApplied(t, res)
				return
			}
			wantRejectedAt(t, res, tc.reason, tc.detail)
		})
	}

	// The limit counts disabled automations too.
	if err := env.db.InTx(t.Context(), func(tx *store.Tx) error {
		for i := range 49 {
			a := store.Automation{ID: mutationID(9000 + i), ProjectID: ptr(newProject), Name: "x", RunAsActorID: testHumanID,
				Trigger: store.AutomationTrigger{Event: "item.created"}, Actions: json.RawMessage(`[]`)}
			if _, err := tx.InsertAutomation(t.Context(), a, env.clock.Now()); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wantRejectedAt(t, env.asSession(t, testHumanID, "admin", "createAutomation", env.automationArgs(automationB)), "automation.limit_reached", "")
}

func TestAutomations_Permissions(t *testing.T) {
	env := newProposalsEnv(t)
	for _, role := range []string{"member", "guest"} {
		wantRejectedAt(t, env.asSession(t, testHumanID, role, "createAutomation", env.automationArgs(automationA)), "permission.denied", "")
	}
	// A person's token isn't enough: only a session can own the agent.
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}
	assertProblem(t, env.send(t, "createAutomation", env.automationArgs(automationA)), http.StatusForbidden, "permission.denied")
	// Agents can't submit it directly.
	if rec := env.sendAs(t, env.agent, "createAutomation", env.automationArgs(automationA)); rec.Code != http.StatusForbidden {
		t.Fatalf("agent = %d %s", rec.Code, rec.Body)
	}
}

func TestAutomations_ChangeSetRunsAsTheApplier(t *testing.T) {
	env := newProposalsEnv(t)
	grace := env.issue(t, reviewerID, "", "config:propose")
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "member"}
	step := map[string]any{"name": "createAutomation", "version": 1, "args": env.automationArgs(automationA)}
	decodeResult(t, env.sendAs(t, grace, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "Close on reply", "steps": []any{step}}))

	version := env.config(t, env.token).ConfigVersion
	wantApplied(t, env.asSession(t, testHumanID, "admin", "applyChangeSet", map[string]any{"change_set_id": changeSetA, "expected_config_version": version}))
	created := env.lastEvent(t, "automation.created")
	var payload struct {
		Automation struct {
			RunAsActorID string `json:"run_as_actor_id"`
		} `json:"automation"`
	}
	_ = json.Unmarshal(created.Payload, &payload)
	if payload.Automation.RunAsActorID != testHumanID || created.ActorID != reviewerID || created.Mutation.Name != "applyChangeSet" {
		t.Fatalf("automation.created = %+v, %s", created, created.Payload)
	}
	if _, err := env.db.BuiltinAgent(t.Context(), reviewerID, "automations"); err == nil {
		t.Fatal("the author got an Automations agent")
	}
	if _, err := env.db.BuiltinAgent(t.Context(), testHumanID, "automations"); err != nil {
		t.Fatalf("the applier has no Automations agent: %v", err)
	}
}

func TestAutomations_UpdateAndDelete(t *testing.T) {
	env := newProposalsEnv(t)
	wantApplied(t, env.asSession(t, testHumanID, "admin", "createAutomation", env.automationArgs(automationA)))

	// An update that changes nothing writes nothing.
	before := env.countEvents(t, "automation.updated")
	wantApplied(t, env.asSession(t, testHumanID, "admin", "updateAutomation", map[string]any{"automation_id": automationA,
		"fields": map[string]any{"name": "Close on reply", "trigger": env.automationArgs(automationA)["trigger"]}}))
	if env.countEvents(t, "automation.updated") != before {
		t.Fatal("a no-op update wrote an event")
	}

	wantApplied(t, env.asSession(t, testHumanID, "admin", "updateAutomation", map[string]any{"automation_id": automationA,
		"fields": map[string]any{"name": "Reopen", "enabled": false}}))
	updated := env.lastEvent(t, "automation.updated")
	var changes struct {
		Changes map[string]struct{ From, To any } `json:"changes"`
		Version int64                             `json:"version"`
	}
	_ = json.Unmarshal(updated.Payload, &changes)
	if len(changes.Changes) != 2 || changes.Changes["name"].To != "Reopen" || changes.Changes["enabled"].To != false || changes.Version != 2 {
		t.Fatalf("automation.updated = %s", updated.Payload)
	}

	// Another admin takes it over with an empty update.
	wantApplied(t, env.asSession(t, reviewerID, "admin", "updateAutomation", map[string]any{"automation_id": automationA, "fields": map[string]any{}}))
	changes.Changes = nil
	_ = json.Unmarshal(env.lastEvent(t, "automation.updated").Payload, &changes)
	if len(changes.Changes) != 1 || changes.Changes["run_as_actor_id"].From != testHumanID || changes.Changes["run_as_actor_id"].To != reviewerID {
		t.Fatalf("take-over changes = %+v", changes.Changes)
	}
	if _, err := env.db.BuiltinAgent(t.Context(), reviewerID, "automations"); err != nil {
		t.Fatalf("the new person has no agent: %v", err)
	}

	wantRejectedAt(t, env.asSession(t, testHumanID, "member", "deleteAutomation", map[string]any{"automation_id": automationA}), "permission.denied", "")
	wantApplied(t, env.asSession(t, testHumanID, "admin", "deleteAutomation", map[string]any{"automation_id": automationA}))
	env.lastEvent(t, "automation.deleted")
	wantRejectedAt(t, env.asSession(t, testHumanID, "admin", "deleteAutomation", map[string]any{"automation_id": automationA}), "automation.not_found", "")
	wantRejectedAt(t, env.asSession(t, testHumanID, "admin", "updateAutomation", map[string]any{"automation_id": automationA, "fields": map[string]any{}}), "automation.not_found", "")
	if cfg := env.config(t, env.token); len(cfg.Automations) != 0 {
		t.Fatalf("config = %+v", cfg.Automations)
	}
}

// previewAsSession previews a change set as a person signed in with a
// session.
func (e *proposalsEnv) previewAsSession(t *testing.T, actorID, role, id string) mutate.Preview {
	t.Helper()
	catalog, err := spec.Mutations()
	if err != nil {
		t.Fatal(err)
	}
	actor, err := e.db.GetActor(t.Context(), actorID)
	if err != nil {
		t.Fatal(err)
	}
	ex := e.api.executor(Workspace{DB: e.db}, catalog)
	p, rej, err := ex.PreviewChangeSet(t.Context(), mutate.Caller{Actor: actor,
		Viewer: store.Viewer{ActorID: actorID, PrincipalID: actorID, Role: role, AllScopes: true, Now: e.clock.Now()}}, id)
	if err != nil || rej != nil {
		t.Fatalf("preview = %v, %v", rej, err)
	}
	return p
}

func TestAutomations_PreviewAndRevert(t *testing.T) {
	env := newProposalsEnv(t)
	const automationC = "0193a5e0-0000-7000-8000-00000000a703"
	wantApplied(t, env.asSession(t, testHumanID, "admin", "createAutomation", env.automationArgs(automationA)))
	deleted := env.automationArgs(automationC)
	deleted["name"] = "Goes away"
	wantApplied(t, env.asSession(t, testHumanID, "admin", "createAutomation", deleted))
	before := env.config(t, env.token).Automations

	steps := []any{
		map[string]any{"name": "createAutomation", "version": 1, "args": env.automationArgs(automationB)},
		map[string]any{"name": "updateAutomation", "version": 1, "args": map[string]any{"automation_id": automationA, "fields": map[string]any{"name": "Renamed", "enabled": false}}},
		map[string]any{"name": "deleteAutomation", "version": 1, "args": map[string]any{"automation_id": automationC}},
	}
	decodeResult(t, env.send(t, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "Rework", "steps": steps}))

	// Another admin previews it: the effects show, and nothing is kept,
	// not even an Automations agent for them.
	p := env.previewAsSession(t, reviewerID, "admin", changeSetA)
	var types []string
	for _, s := range p.Steps {
		if s.Status != "ok" || s.Irreversible || s.ItemsAffected != 0 {
			t.Fatalf("step = %+v", s)
		}
		for _, e := range s.Effects {
			types = append(types, e.Type)
		}
	}
	if !p.OK || !slices.Equal(types, []string{"automation.created", "automation.updated", "automation.deleted"}) {
		t.Fatalf("preview = %+v, effects %v", p, types)
	}
	if _, err := env.db.BuiltinAgent(t.Context(), reviewerID, "automations"); err == nil {
		t.Fatal("a preview kept an agent")
	}
	// A member previewing sees the steps refused.
	if p := env.previewAsSession(t, testHumanID, "member", changeSetA); p.OK || p.Steps[0].ReasonKey != "permission.denied" {
		t.Fatalf("member preview = %+v", p)
	}

	version := env.config(t, env.token).ConfigVersion
	wantApplied(t, env.asSession(t, testHumanID, "admin", "applyChangeSet", map[string]any{"change_set_id": changeSetA, "expected_config_version": version}))
	applied, _ := env.changeSet(t, env.token, changeSetA)
	var inverse []struct{ Name string }
	_ = json.Unmarshal(applied.InverseSteps, &inverse)
	var names []string
	for _, s := range inverse {
		names = append(names, s.Name)
	}
	if !slices.Equal(names, []string{"createAutomation", "updateAutomation", "deleteAutomation"}) {
		t.Fatalf("inverse = %v (%s)", names, applied.InverseSteps)
	}

	wantApplied(t, env.asSession(t, testHumanID, "admin", "revertChangeSet", map[string]any{"change_set_id": changeSetA, "revert_change_set_id": changeSetB, "title": "Undo"}))
	version = env.config(t, env.token).ConfigVersion
	wantApplied(t, env.asSession(t, testHumanID, "admin", "applyChangeSet", map[string]any{"change_set_id": changeSetB, "expected_config_version": version}))
	after := env.config(t, env.token).Automations
	if len(after) != 2 {
		t.Fatalf("after revert = %+v", after)
	}
	for i := range before {
		b, a := before[i], after[i]
		if a.ID != b.ID || a.Name != b.Name || a.Enabled != b.Enabled || !sameJSONText(a.Actions, b.Actions) || a.RunAsActorID != testHumanID {
			t.Errorf("automation %d: before %+v, after %+v", i, b, a)
		}
	}
}

func sameJSONText(a, b json.RawMessage) bool {
	var va, vb any
	_ = json.Unmarshal(a, &va)
	_ = json.Unmarshal(b, &vb)
	ra, _ := json.Marshal(va)
	rb, _ := json.Marshal(vb)
	return string(ra) == string(rb)
}

// pendingRuns lists the automations with a run queued for each event type.
func (e *proposalsEnv) pendingRuns(t *testing.T) map[string][]string {
	t.Helper()
	runs, err := e.db.ClaimAutomationRuns(t.Context(), e.clock.Now(), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	events, err := e.db.EventsAfter(t.Context(), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, r := range runs {
		for _, ev := range events {
			if ev.Seq == r.EventSeq {
				out[ev.Type] = append(out[ev.Type], r.AutomationID)
			}
		}
	}
	return out
}

func TestAutomations_QueuedByItemChanges(t *testing.T) {
	env := newProposalsEnv(t)
	wantApplied(t, env.asSession(t, testHumanID, "admin", "createAutomation", env.automationArgs(automationA)))
	wantApplied(t, env.asSession(t, testHumanID, "admin", "createAutomation", map[string]any{"automation_id": automationB, "name": "Any change",
		"trigger": map[string]any{"event": "item.updated"},
		"actions": []any{map[string]any{"name": "addComment", "version": 1, "args": map[string]any{"item_id": "@item", "body_md": "Changed"}}}}))

	wantApplied(t, env.asSession(t, testHumanID, "member", "addComment", map[string]any{"comment_id": "0193a5e0-0000-7000-8000-00000000a7d1", "item_id": item1, "body_md": "Hi"}))
	wantApplied(t, env.asSession(t, testHumanID, "member", "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["in_progress"]}))
	// A configuration change that moves items triggers nothing.
	const review = "0193a5e0-0000-7000-8000-00000000a7d3"
	wantApplied(t, env.asSession(t, testHumanID, "admin", "createStatus", map[string]any{"status_id": review, "project_id": newProject, "name": "Review", "category": "in_progress"}))
	wantApplied(t, env.asSession(t, testHumanID, "admin", "deleteStatus", map[string]any{"status_id": env.statuses["in_progress"], "replacement_status_id": review}))
	// Nor does a change an automation made.
	catalog, _ := spec.Mutations()
	ada, _ := env.db.GetActor(t.Context(), testHumanID)
	ex := env.api.executor(Workspace{DB: env.db}, catalog)
	res, err := ex.Submit(t.Context(),
		mutate.Caller{Actor: ada, Viewer: store.Viewer{ActorID: testHumanID, PrincipalID: testHumanID, Role: "admin", AllScopes: true, Now: env.clock.Now()}, AutomationID: automationB},
		mutate.Request{ClientMutationID: mutationID(950), Name: "setStatus", Version: 1, Args: json.RawMessage(`{"item_id":"` + item1 + `","status_id":"` + env.statuses["done"] + `"}`)})
	if err != nil || res.Status != "applied" {
		t.Fatalf("automated change = %+v, %v", res, err)
	}

	got := env.pendingRuns(t)
	want := map[string][]string{"comment.created": {automationA}, "item.updated": {automationB}}
	if len(got) != len(want) || !slices.Equal(got["comment.created"], want["comment.created"]) || !slices.Equal(got["item.updated"], want["item.updated"]) {
		t.Fatalf("queued runs = %v, want %v", got, want)
	}

	// Editing an automation drops its pending runs.
	wantApplied(t, env.asSession(t, testHumanID, "member", "addComment", map[string]any{"comment_id": "0193a5e0-0000-7000-8000-00000000a7d2", "item_id": item1, "body_md": "Again"}))
	wantApplied(t, env.asSession(t, testHumanID, "admin", "updateAutomation", map[string]any{"automation_id": automationA, "fields": map[string]any{"name": "Renamed"}}))
	if got := env.pendingRuns(t); len(got) != 1 || !slices.Equal(got["item.updated"], []string{automationB}) {
		t.Fatalf("runs left after the edit: %v, want only the other automation's", got)
	}
	wantApplied(t, env.asSession(t, testHumanID, "admin", "deleteAutomation", map[string]any{"automation_id": automationB}))
	if got := env.pendingRuns(t); len(got) != 0 {
		t.Fatalf("runs left after the delete: %v", got)
	}
}
