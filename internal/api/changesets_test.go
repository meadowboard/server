package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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

func TestChangeSets_RecordTheirSource(t *testing.T) {
	env := newItemsEnv(t)
	source := map[string]any{"playbook_id": "core.support_desk", "playbook_version": "1.0.0", "answers": map[string]any{"project_key": "SUP"}}
	decodeResult(t, env.send(t, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "Support desk", "steps": labelSteps(map[string]any{"$new": "bug"}), "source": source}))
	cs, _ := env.changeSet(t, env.token, changeSetA)
	if cs.Source == nil || cs.Source.PlaybookID != "core.support_desk" || cs.Source.PlaybookVersion != "1.0.0" || string(cs.Source.Answers) != `{"project_key":"SUP"}` {
		t.Fatalf("source = %+v", cs.Source)
	}
	var created struct {
		ChangeSet wire.ChangeSet `json:"change_set"`
	}
	if ev := env.lastEvent(t, "change_set.created"); json.Unmarshal(ev.Payload, &created) != nil || created.ChangeSet.Source == nil || created.ChangeSet.Source.PlaybookID != "core.support_desk" {
		t.Fatalf("created payload = %s", ev.Payload)
	}

	// Changed answers replace it; the same source again changes nothing.
	source["answers"] = map[string]any{"project_key": "HELP"}
	decodeResult(t, env.send(t, "updateChangeSet", map[string]any{"change_set_id": changeSetA, "fields": map[string]any{"source": source}}))
	if cs, _ := env.changeSet(t, env.token, changeSetA); cs.Version != 2 || cs.Source == nil || string(cs.Source.Answers) != `{"project_key":"HELP"}` {
		t.Fatalf("after update = %+v", cs)
	}
	decodeResult(t, env.send(t, "updateChangeSet", map[string]any{"change_set_id": changeSetA, "fields": map[string]any{"source": source}}))
	if cs, _ := env.changeSet(t, env.token, changeSetA); cs.Version != 2 {
		t.Fatalf("a no-op update bumped the version to %d", cs.Version)
	}
	// Null clears it.
	decodeResult(t, env.send(t, "updateChangeSet", map[string]any{"change_set_id": changeSetA, "fields": map[string]any{"source": nil}}))
	if cs, _ := env.changeSet(t, env.token, changeSetA); cs.Source != nil {
		t.Fatalf("source = %+v", cs.Source)
	}

	// Without a source there is none, and a malformed one is rejected.
	decodeResult(t, env.send(t, "createChangeSet", map[string]any{"change_set_id": changeSetB, "title": "Bugs", "steps": labelSteps(map[string]any{"$new": "bug"})}))
	if cs, _ := env.changeSet(t, env.token, changeSetB); cs.Source != nil {
		t.Fatalf("source = %+v", cs.Source)
	}
	for _, bad := range []map[string]any{
		{"playbook_id": "Support", "playbook_version": "1.0.0", "answers": map[string]any{}},
		{"playbook_id": "core.support_desk", "playbook_version": "1", "answers": map[string]any{}},
		{"playbook_id": "core.support_desk", "playbook_version": "1.0.0"},
	} {
		assertProblem(t, env.send(t, "updateChangeSet", map[string]any{"change_set_id": changeSetB, "fields": map[string]any{"source": bad}}), http.StatusBadRequest, "mutation.args_invalid")
	}
}

func (e *itemsEnv) preview(t *testing.T, token, id string) (changeSetPreviewJSON, *httptest.ResponseRecorder) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/change-sets/"+id+"/preview", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	var out changeSetPreviewJSON
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return out, rec
}

func TestChangeSets_PreviewChangesNothing(t *testing.T) {
	env := newItemsEnv(t)
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}
	const item = "0193a5e0-0000-7000-8000-00000000c5f1"
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item, "project_id": newProject, "title": "Moves"}))
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item, "status_id": env.statuses["in_progress"]}))
	env.withAgentClient(t, "config:propose")
	agent := env.issue(t, testAgentID, testHumanID, "config:propose")
	steps := append(labelSteps(map[string]any{"$new": "bug"}),
		map[string]any{"name": "createLabel", "version": 1, "args": map[string]any{"label_id": map[string]any{"$new": "again"}, "project_id": newProject, "name": "Defect", "color": "red"}},
		map[string]any{"name": "createStatus", "version": 1, "args": map[string]any{"status_id": map[string]any{"$new": "review"}, "project_id": newProject, "name": "Review", "category": "in_progress"}},
		map[string]any{"name": "deleteStatus", "version": 1, "args": map[string]any{"status_id": env.statuses["in_progress"], "replacement_status_id": map[string]any{"$new": "review"}}},
	)
	decodeResult(t, env.sendAs(t, agent, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "Rework", "steps": steps}))
	version, _ := env.db.ConfigVersion(t.Context())
	lastSeq := func() int64 {
		var seq int64
		_ = env.db.InTx(t.Context(), func(tx *store.Tx) (err error) { seq, err = tx.LastSeq(t.Context()); return err })
		return seq
	}
	seqBefore := lastSeq()

	got, rec := env.preview(t, env.token, changeSetA)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview = %d %s", rec.Code, rec.Body)
	}
	if got.ChangeSetID != changeSetA || got.ConfigVersion != version || got.OK || len(got.Steps) != 5 {
		t.Fatalf("preview = %+v", got)
	}
	if s := got.Steps[0]; s.Status != "ok" || len(s.Effects) != 1 || s.Effects[0].Type != "label.created" || s.Irreversible || s.Title != nil {
		t.Fatalf("step 0 = %+v", s)
	}
	if s := got.Steps[1]; s.Status != "ok" || len(s.Effects) != 1 || s.Effects[0].Type != "label.updated" {
		t.Fatalf("step 1 = %+v", s)
	}
	// Step 1 renamed the label to Defect, so a second Defect is taken.
	if s := got.Steps[2]; s.Status != "rejected" || s.ReasonKey == nil || *s.ReasonKey != "label.name_taken" || len(s.Effects) != 0 ||
		s.Title == nil || *s.Title != "msg:label.name_taken" {
		t.Fatalf("step 2 = %+v", s)
	}
	if s := got.Steps[4]; s.Status != "ok" || !s.Irreversible || s.ItemsAffected != 1 || s.Effects[len(s.Effects)-1].Type != "status.deleted" {
		t.Fatalf("step 4 = %+v %v", s, deref(s.ReasonKey))
	}

	// Nothing changed.
	if v, _ := env.db.ConfigVersion(t.Context()); v != version {
		t.Fatalf("config version %d, want %d", v, version)
	}
	if seq := lastSeq(); seq != seqBefore {
		t.Fatalf("events were kept: seq %d, want %d", seq, seqBefore)
	}
	w := env.workflow(t)
	if len(w.Labels) != 0 || len(w.Statuses) != 5 {
		t.Fatalf("workflow changed: %d labels, %d statuses", len(w.Labels), len(w.Statuses))
	}
	if cs, _ := env.changeSet(t, env.token, changeSetA); cs.Status != "open" || cs.Version != 1 || string(cs.AppliedSteps) != "null" {
		t.Fatalf("change set = %+v", cs)
	}

	// The author may preview its own draft; others can't see it.
	if _, rec := env.preview(t, agent, changeSetA); rec.Code != http.StatusOK {
		t.Fatalf("author preview = %d %s", rec.Code, rec.Body)
	}
	env.colleague(t)
	grace := env.issue(t, reviewerID, "", "config:propose")
	_, rec = env.preview(t, grace, changeSetA)
	assertProblem(t, rec, http.StatusNotFound, "change_set.not_found")

	// An author that may no longer draft makes the preview fail.
	if err := env.db.InTx(t.Context(), func(tx *store.Tx) error {
		a, err := tx.LockAgent(t.Context(), testAgentID)
		if err != nil {
			return err
		}
		a.GrantedScopes = []string{"items:read"}
		return tx.UpdateAgentRecord(t.Context(), a, env.clock.Now())
	}); err != nil {
		t.Fatal(err)
	}
	_, rec = env.preview(t, env.token, changeSetA)
	assertProblem(t, rec, http.StatusForbidden, "change_set.author_not_allowed")

	decodeResult(t, env.send(t, "discardChangeSet", map[string]any{"change_set_id": changeSetA}))
	_, rec = env.preview(t, env.token, changeSetA)
	assertProblem(t, rec, http.StatusUnprocessableEntity, "change_set.not_open")
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func TestChangeSets_Apply(t *testing.T) {
	env := newItemsEnv(t)
	env.withAgentClient(t, "config:propose")
	agent := env.issue(t, testAgentID, testHumanID, "config:propose")
	decodeResult(t, env.sendAs(t, agent, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "Track bugs", "steps": labelSteps(map[string]any{"$new": "bug"})}))
	version, _ := env.db.ConfigVersion(t.Context())
	apply := func(token string, expected int64) *httptest.ResponseRecorder {
		return env.sendAs(t, token, "applyChangeSet", map[string]any{"change_set_id": changeSetA, "expected_config_version": expected})
	}

	// Only owners and admins apply; agents never do.
	assertProblem(t, apply(env.token, version), http.StatusForbidden, "permission.denied")
	assertProblem(t, apply(agent, version), http.StatusForbidden, "permission.denied")
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}

	// A stale version is a conflict, and nothing changes.
	res := decodeResult(t, apply(env.token, version-1))
	if res.Status != "conflict" || string(res.Current) != fmt.Sprintf(`{"config_version":%d}`, version) {
		t.Fatalf("stale apply = %+v %s", res, res.Current)
	}

	res = decodeResult(t, apply(env.token, version))
	if res.Status != "applied" {
		t.Fatalf("apply = %+v", res)
	}
	cs, _ := env.changeSet(t, env.token, changeSetA)
	if after, _ := env.db.ConfigVersion(t.Context()); after != version+1 || cs.Status != "applied" || cs.AppliedByActorID == nil || *cs.AppliedByActorID != testHumanID ||
		cs.AppliedConfigVer == nil || *cs.AppliedConfigVer != version+1 || cs.AppliedAt == nil {
		t.Fatalf("after apply: version %d, change set %+v", after, cs)
	}
	labels := env.workflow(t).Labels
	if len(labels) != 1 || labels[0].ID != cs.Aliases["bug"] || labels[0].Name != "Defect" {
		t.Fatalf("labels = %+v", labels)
	}
	// What each step did is kept, as its preview showed it.
	var did []struct {
		Index         int    `json:"index"`
		Name          string `json:"name"`
		Irreversible  bool   `json:"irreversible"`
		ItemsAffected int    `json:"items_affected"`
		Effects       []struct {
			Type    string            `json:"type"`
			Subject wire.EventSubject `json:"subject"`
			Payload map[string]any    `json:"payload"`
		} `json:"effects"`
	}
	if err := json.Unmarshal(cs.AppliedSteps, &did); err != nil || len(did) != 2 {
		t.Fatalf("applied_steps = %s (%v)", cs.AppliedSteps, err)
	}
	if s := did[0]; s.Index != 0 || s.Name != "createLabel" || s.Irreversible || s.ItemsAffected != 0 || len(s.Effects) != 1 ||
		s.Effects[0].Type != "label.created" || s.Effects[0].Subject.Kind != "label" || s.Effects[0].Subject.ID != cs.Aliases["bug"] {
		t.Fatalf("applied step 0 = %+v", s)
	}
	if s := did[1]; s.Index != 1 || s.Name != "updateLabel" || len(s.Effects) != 1 || s.Effects[0].Type != "label.updated" || s.Effects[0].Payload == nil {
		t.Fatalf("applied step 1 = %+v", s)
	}
	// The steps' events keep the author's provenance and name the apply.
	created := env.lastEvent(t, "label.created")
	if created.ActorID != testAgentID || created.OnBehalfOfID != testHumanID || created.Mutation == nil || created.Mutation.Name != "applyChangeSet" {
		t.Fatalf("label.created = %+v %+v", created, created.Mutation)
	}
	applied := env.lastEvent(t, "change_set.applied")
	if applied.Seq != res.Seq || applied.Seq <= env.lastEvent(t, "label.updated").Seq {
		t.Fatalf("change_set.applied seq %d, result seq %d", applied.Seq, res.Seq)
	}
	assertProblem(t, apply(env.token, version+1), http.StatusUnprocessableEntity, "change_set.not_open")
}

func TestChangeSets_ApplyIsAllOrNothing(t *testing.T) {
	env := newItemsEnv(t)
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}
	steps := append(labelSteps(map[string]any{"$new": "bug"}),
		map[string]any{"name": "createLabel", "version": 1, "args": map[string]any{"label_id": map[string]any{"$new": "again"}, "project_id": newProject, "name": "Defect", "color": "red"}})
	decodeResult(t, env.send(t, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "Clash", "steps": steps}))
	version, _ := env.db.ConfigVersion(t.Context())
	rec := env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetA, "expected_config_version": version})
	assertProblem(t, rec, http.StatusUnprocessableEntity, "change_set.step_failed")
	var p Problem
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	if p.Detail != "/steps/2" {
		t.Fatalf("detail = %q", p.Detail)
	}
	if after, _ := env.db.ConfigVersion(t.Context()); after != version {
		t.Fatalf("version %d, want %d", after, version)
	}
	if labels := env.workflow(t).Labels; len(labels) != 0 {
		t.Fatalf("a failed apply kept labels: %+v", labels)
	}
	if cs, _ := env.changeSet(t, env.token, changeSetA); cs.Status != "open" {
		t.Fatalf("status = %s", cs.Status)
	}
}

func TestChangeSets_Revert(t *testing.T) {
	env := newItemsEnv(t)
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}
	const old = "0193a5e0-0000-7000-8000-00000000c5a1"
	decodeResult(t, env.send(t, "createLabel", map[string]any{"label_id": old, "project_id": newProject, "name": "Old", "color": "blue"}))
	before := env.workflow(t)
	steps := []any{
		map[string]any{"name": "createLabel", "version": 1, "args": map[string]any{"label_id": map[string]any{"$new": "bug"}, "project_id": newProject, "name": "Bug", "color": "red"}},
		map[string]any{"name": "updateProject", "version": 1, "args": map[string]any{"project_id": newProject, "fields": map[string]any{"name": "Web app"}}},
		map[string]any{"name": "createStatus", "version": 1, "args": map[string]any{"status_id": map[string]any{"$new": "review"}, "project_id": newProject, "name": "Review", "category": "in_progress"}},
		map[string]any{"name": "deleteLabel", "version": 1, "args": map[string]any{"label_id": old}},
	}
	decodeResult(t, env.send(t, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "Rework", "steps": steps}))
	version, _ := env.db.ConfigVersion(t.Context())
	decodeResult(t, env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetA, "expected_config_version": version}))

	applied, _ := env.changeSet(t, env.token, changeSetA)
	var inverse []struct{ Name string }
	if err := json.Unmarshal(applied.InverseSteps, &inverse); err != nil {
		t.Fatalf("inverse_steps = %s", applied.InverseSteps)
	}
	names := []string{}
	for _, s := range inverse {
		names = append(names, s.Name)
	}
	if fmt.Sprint(names) != "[createLabel deleteStatus updateProject deleteLabel]" {
		t.Fatalf("inverse = %v", names)
	}

	// Reverting an open change set is refused; reverting the applied one
	// drafts a new change set and changes nothing yet.
	decodeResult(t, env.send(t, "createChangeSet", map[string]any{"change_set_id": "0193a5e0-0000-7000-8000-00000000c5a2", "title": "Draft", "steps": labelSteps(map[string]any{"$new": "x"})}))
	assertProblem(t, env.send(t, "revertChangeSet", map[string]any{"change_set_id": "0193a5e0-0000-7000-8000-00000000c5a2", "revert_change_set_id": changeSetB, "title": "Undo"}), http.StatusUnprocessableEntity, "change_set.not_applied")
	decodeResult(t, env.send(t, "revertChangeSet", map[string]any{"change_set_id": changeSetA, "revert_change_set_id": changeSetB, "title": "Undo rework"}))
	revert, _ := env.changeSet(t, env.token, changeSetB)
	if revert.Status != "open" || revert.RevertsID == nil || *revert.RevertsID != changeSetA || revert.AuthorActorID != testHumanID {
		t.Fatalf("revert = %+v", revert)
	}

	preview, rec := env.preview(t, env.token, changeSetB)
	if rec.Code != http.StatusOK || !preview.OK {
		t.Fatalf("preview = %d %+v", rec.Code, preview)
	}
	version, _ = env.db.ConfigVersion(t.Context())
	decodeResult(t, env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetB, "expected_config_version": version}))
	after := env.workflow(t)
	if after.Project.Name != before.Project.Name || len(after.Statuses) != len(before.Statuses) || len(after.Labels) != 1 ||
		after.Labels[0].ID != old || after.Labels[0].Name != "Old" || after.Labels[0].Color != "blue" {
		t.Fatalf("after revert: %+v", after)
	}
}

// A change set can create a view in a project an earlier step created.
func TestChangeSets_ViewInANewProject(t *testing.T) {
	env := newItemsEnv(t)
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}
	project := map[string]any{"$new": "project"}
	decodeResult(t, env.send(t, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": "Docs", "steps": []any{
		map[string]any{"name": "createProject", "version": 1, "args": map[string]any{"project_id": project, "key": "DOC", "name": "Docs"}},
		map[string]any{"name": "createView", "version": 1, "args": map[string]any{"view_id": map[string]any{"$new": "view"}, "name": "Board",
			"scope": map[string]any{"kind": "project", "id": project}, "shared": true, "layout": "board"}},
	}}))
	if p, rec := env.preview(t, env.token, changeSetA); !p.OK {
		t.Fatalf("preview = %s", rec.Body)
	}
	decodeResult(t, env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetA, "expected_config_version": env.config(t, env.token).ConfigVersion}))
	if views := env.config(t, env.token).Views; len(views) != 1 || views[0].Name != "Board" {
		t.Fatalf("views = %+v", views)
	}
}
