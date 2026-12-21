package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/mutate"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

func (e *testEnv) mutate(t *testing.T, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/mutations", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	return rec
}

// mutationID returns a distinct client_mutation_id for n: a UUIDv7
// created an hour before the test clock, as clients create ids shortly
// before sending them.
func mutationID(n int) string { return fmt.Sprintf("01a2dfb6-5c00-7000-8000-%012x", 0xf00000+n) }

func createProjectBody(id int, projectID, key string) map[string]any {
	return map[string]any{
		"client_mutation_id": mutationID(id), "name": "createProject", "version": 1,
		// Kanban with cycles: the defaults before projects had methods,
		// which most tests are written against.
		"args": map[string]any{"project_id": projectID, "key": key, "name": "  Website  ", "method": "kanban", "features": []string{"cycles"}},
	}
}

const newProject = "0193a5e0-0000-7000-8000-00000000f001"

func decodeResult(t *testing.T, rec *httptest.ResponseRecorder) mutationResultJSON {
	t.Helper()
	var res mutationResultJSON
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &res) != nil {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	return res
}

func TestCreateProject_AppliesOnceAndRecordsAnEvent(t *testing.T) {
	env := newTestEnv(t)
	token := env.issue(t, testHumanID, "", "projects:write", "projects:read")
	body := createProjectBody(1, newProject, "WEB")
	body["evidence"] = map[string]any{"links": []any{map[string]any{"url": "https://example.com/plan"}}}

	res := decodeResult(t, env.mutate(t, token, body))
	if res.Status != "applied" || res.Seq == 0 {
		t.Fatalf("result = %+v", res)
	}
	// Resending returns the original result and changes nothing.
	if again := decodeResult(t, env.mutate(t, token, body)); again.Status != res.Status || again.Seq != res.Seq {
		t.Fatalf("resend = %+v, want %+v", again, res)
	}

	rec := env.get("/v1/projects/"+newProject, "Bearer "+token)
	var detail projectDetailJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("get project = %d %s", rec.Code, rec.Body)
	}
	if detail.Project.Name != "Website" || detail.Project.Visibility != "workspace" || len(detail.Statuses) != 5 || *detail.Statuses[0].NameKey != "status.backlog" {
		t.Fatalf("project = %+v", detail)
	}

	events, err := env.db.EventsAfter(context.Background(), 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	var created []store.Event
	for _, e := range events {
		if e.Type == "project.created" {
			created = append(created, e)
		}
	}
	if len(created) != 1 || created[0].Seq != res.Seq || created[0].Mutation == nil || created[0].Mutation.ClientMutationID != mutationID(1) || created[0].OnBehalfOfID != testHumanID {
		t.Fatalf("project.created events = %+v", created)
	}
	catalog, _ := spec.Mutations()
	if err := catalog.ValidateEventPayload("project.created", created[0].Payload); err != nil {
		t.Fatalf("payload %s does not match the spec: %v", created[0].Payload, err)
	}
}

func TestCreateProject_PrivateProjectStartsWithItsCreators(t *testing.T) {
	env := newTestEnv(t)
	env.withAgentClient(t)
	env.setAutonomy(t, "auto")
	token := env.issue(t, testAgentID, testHumanID, "projects:write", "projects:read")
	body := createProjectBody(1, newProject, "SEC")
	body["args"].(map[string]any)["visibility"] = "private"
	decodeResult(t, env.mutate(t, token, body))

	// The owner sees it through membership, even as a guest.
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "guest"}
	if rec := env.get("/v1/projects/"+newProject, "Bearer "+token); rec.Code != http.StatusOK {
		t.Fatalf("get private project = %d %s", rec.Code, rec.Body)
	}
}

func (e *testEnv) setAutonomy(t *testing.T, level string) {
	t.Helper()
	if err := e.db.InTx(context.Background(), func(tx *store.Tx) error {
		return tx.SetAgentAutonomy(context.Background(), testAgentID, level)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSubmitMutation_Rejections(t *testing.T) {
	env := newTestEnv(t)
	env.withAgentClient(t)
	human := env.issue(t, testHumanID, "", "projects:write")
	noScope := env.issue(t, testHumanID, "", "projects:read")
	agent := env.issue(t, testAgentID, testHumanID, "projects:write")
	decodeResult(t, env.mutate(t, human, createProjectBody(1, newProject, "WEB")))

	with := func(id int, change func(map[string]any)) map[string]any {
		b := createProjectBody(id, "0193a5e0-0000-7000-8000-00000000f002", "APP")
		change(b)
		return b
	}
	args := func(b map[string]any) map[string]any { return b["args"].(map[string]any) }
	tests := []struct {
		name   string
		token  string
		body   map[string]any
		status int
		reason string
		detail string
	}{
		{"key taken", human, createProjectBody(10, "0193a5e0-0000-7000-8000-00000000f003", "WEB"), 422, "project.key_taken", ""},
		{"project id taken", human, createProjectBody(11, newProject, "NEW"), 400, "mutation.id_conflict", "/project_id"},
		{"client mutation id of another actor", agent, createProjectBody(1, newProject, "WEB"), 400, "mutation.id_conflict", ""},
		{"missing arg", human, with(12, func(b map[string]any) { delete(args(b), "key") }), 400, "mutation.args_invalid", "/key"},
		{"blank name", human, with(13, func(b map[string]any) { args(b)["name"] = " \t " }), 400, "mutation.args_invalid", "/name"},
		{"unknown arg", human, with(14, func(b map[string]any) { args(b)["owner"] = "me" }), 400, "mutation.args_invalid", "/owner"},
		{"invalid evidence", human, with(15, func(b map[string]any) {
			b["evidence"] = map[string]any{"commits": []any{map[string]any{"sha": "nope"}}}
		}), 400, "mutation.args_invalid", "/evidence/commits/0/sha"},
		{"unknown mutation", human, with(16, func(b map[string]any) { b["name"] = "dropProject" }), 400, "mutation.unknown", ""},
		{"unsupported version", human, with(17, func(b map[string]any) { b["version"] = 99 }), 400, "mutation.version_unsupported", ""},
		{"scope missing", noScope, with(18, func(map[string]any) {}), 403, "permission.scope_missing", ""},
		{"agent below auto", agent, with(19, func(map[string]any) {}), 403, "permission.denied", ""},
		{"human-only mutation from an agent", agent, map[string]any{"client_mutation_id": mutationID(20), "name": "createAgent", "version": 1, "args": map[string]any{}}, 403, "permission.denied", ""},
		{"no client mutation id", human, with(0, func(b map[string]any) { delete(b, "client_mutation_id") }), 400, "mutation.args_invalid", "/client_mutation_id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for attempt := range 2 { // a resend gets the same answer
				rec := env.mutate(t, tt.token, tt.body)
				assertProblem(t, rec, tt.status, tt.reason)
				var p Problem
				_ = json.Unmarshal(rec.Body.Bytes(), &p)
				if p.Detail != tt.detail {
					t.Fatalf("attempt %d: detail = %q, want %q", attempt, p.Detail, tt.detail)
				}
			}
		})
	}
}

func TestCreateProject_GuestsAreDenied(t *testing.T) {
	env := newTestEnv(t)
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "guest"}
	token := env.issue(t, testHumanID, "", "projects:write")
	assertProblem(t, env.mutate(t, token, createProjectBody(1, newProject, "WEB")), 403, "permission.denied")
}

func TestSubmitMutation_ConcurrentResendsApplyOnce(t *testing.T) {
	env := newTestEnv(t)
	token := env.issue(t, testHumanID, "", "projects:write")
	body := createProjectBody(1, newProject, "WEB")

	results := make(chan *httptest.ResponseRecorder, 5)
	for range 5 {
		go func() { results <- env.mutate(t, token, body) }()
	}
	var seqs []int64
	for range 5 {
		rec := <-results
		var res mutationResultJSON
		_ = json.Unmarshal(rec.Body.Bytes(), &res)
		if rec.Code != http.StatusOK || res.Status != "applied" {
			t.Fatalf("status %d, body %s", rec.Code, rec.Body)
		}
		seqs = append(seqs, res.Seq)
	}
	for _, s := range seqs {
		if s != seqs[0] {
			t.Fatalf("seqs = %v, want all equal", seqs)
		}
	}
	events, _ := env.db.EventsAfter(context.Background(), 0, 100)
	n := 0
	for _, e := range events {
		if e.Type == "project.created" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d project.created events, want 1", n)
	}
}

// Every mutation in the catalogue is implemented now, so the answer for
// one that isn't is checked against an executor that lacks a handler.
func TestSubmitMutation_NotImplemented(t *testing.T) {
	env := newTestEnv(t)
	catalog, err := spec.Mutations()
	if err != nil {
		t.Fatal(err)
	}
	ex := env.api.executor(Workspace{DB: env.db}, catalog)
	delete(ex.Handlers, "createProject")
	actor, err := env.db.GetActor(context.Background(), testHumanID)
	if err != nil {
		t.Fatal(err)
	}
	viewer := store.Viewer{ActorID: testHumanID, PrincipalID: testHumanID, Role: "member", AllScopes: true, Now: env.clock.Now()}
	res, err := ex.Submit(context.Background(), mutate.Caller{Actor: actor, Viewer: viewer},
		mutate.Request{ClientMutationID: mutationID(1), Name: "createProject", Version: 1, Args: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "rejected" || res.HTTPStatus != http.StatusNotImplemented || res.ReasonKey != "mutation.not_implemented" {
		t.Fatalf("result = %+v", res)
	}
}

func TestSubmitMutation_BodyChecks(t *testing.T) {
	env := newTestEnv(t)
	human := env.issue(t, testHumanID, "", "projects:write")
	send := func(contentType string, body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/mutations", bytes.NewReader(body))
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Authorization", "Bearer "+human)
		rec := httptest.NewRecorder()
		env.api.ServeHTTP(rec, req)
		return rec
	}
	tooLarge, err := json.Marshal(map[string]any{"padding": string(bytes.Repeat([]byte("a"), maxMutationBytes))})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name        string
		contentType string
		body        []byte
		status      int
		reason      string
	}{
		{"not json", "text/plain", []byte(`{}`), http.StatusUnsupportedMediaType, "problem.unsupported_media_type"},
		{"too large", "application/json", tooLarge, http.StatusRequestEntityTooLarge, "problem.too_large"},
		{"malformed", "application/json", []byte(`{"name":`), http.StatusBadRequest, "problem.bad_request"},
		{"other json-like type", "application/jsonx", []byte(`{}`), http.StatusUnsupportedMediaType, "problem.unsupported_media_type"},
		{"unknown envelope field", "application/json", withField("bases", map[string]any{"item_version": 1}), http.StatusBadRequest, "problem.bad_request"},
		{"unknown base field", "application/json", withField("base", map[string]any{"itemVersion": 7}), http.StatusBadRequest, "problem.bad_request"},
		{"invalid utf-8", "application/json", []byte("{\"client_mutation_id\":\"\xff\"}"), http.StatusBadRequest, "problem.bad_request"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, send(tt.contentType, tt.body), tt.status, tt.reason)
		})
	}
	t.Run("media type is case-insensitive", func(t *testing.T) {
		body, _ := json.Marshal(createProjectBody(1, newProject, "WEB"))
		if rec := send("Application/JSON; charset=utf-8", body); rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
		}
	})
}

// withField is a valid createProject mutation with one more top-level field.
func withField(name string, value any) []byte {
	m := createProjectBody(2, newProject, "WEB")
	m[name] = value
	b, _ := json.Marshal(m)
	return b
}

// The client may choose the ids of the default statuses.
func TestCreateProject_ChosenStatusIDs(t *testing.T) {
	env := newTestEnv(t)
	token := env.issue(t, testHumanID, "", "projects:write", "projects:read")
	const todo, done = "0193a5e0-0000-7000-8000-00000000d001", "0193a5e0-0000-7000-8000-00000000d002"
	body := createProjectBody(1, newProject, "WEB")
	body["args"].(map[string]any)["status_ids"] = map[string]any{"todo": todo, "done": todo}
	rec := env.mutate(t, token, body)
	assertProblem(t, rec, http.StatusBadRequest, "mutation.args_invalid")
	if p := problemOf(t, rec); p.Detail != "/status_ids/done" {
		t.Fatalf("detail = %q", p.Detail)
	}
	body = createProjectBody(2, newProject, "WEB")
	body["args"].(map[string]any)["status_ids"] = map[string]any{"todo": todo, "done": strings.ToUpper(done)}
	decodeResult(t, env.mutate(t, token, body))
	var detail projectDetailJSON
	_ = json.Unmarshal(env.get("/v1/projects/"+newProject, "Bearer "+token).Body.Bytes(), &detail)
	ids := map[string]string{}
	for _, s := range detail.Statuses {
		ids[s.Category] = s.ID
	}
	if len(ids) != 5 || ids["todo"] != todo || ids["done"] != done || ids["backlog"] == "" {
		t.Fatalf("statuses = %v", ids)
	}
	// A taken id is a conflict.
	body = createProjectBody(3, "0193a5e0-0000-7000-8000-00000000f002", "APP")
	body["args"].(map[string]any)["status_ids"] = map[string]any{"backlog": done}
	rec = env.mutate(t, token, body)
	assertProblem(t, rec, http.StatusBadRequest, "mutation.id_conflict")
	if p := problemOf(t, rec); p.Detail != "/status_ids/backlog" {
		t.Fatalf("detail = %q", p.Detail)
	}
}

// A mutation an automation's run submits records the automation on every
// event it writes, and the event's wire form carries it (specs/events.md).
func TestSubmit_RecordsTheAutomationOnItsEvents(t *testing.T) {
	env := newProposalsEnv(t)
	env.setRole(testHumanAccount, "owner")
	catalog, err := spec.Mutations()
	if err != nil {
		t.Fatal(err)
	}
	ada, _ := env.db.GetActor(t.Context(), testHumanID)
	ex := env.api.executor(Workspace{DB: env.db}, catalog)
	const automation = "0193f000-0000-7000-8000-00000000a7a1"
	caller := mutate.Caller{Actor: ada, Viewer: store.Viewer{ActorID: testHumanID, PrincipalID: testHumanID, Role: "owner", AllScopes: true, Now: env.clock.Now()}, AutomationID: automation}
	res, err := ex.Submit(t.Context(), caller, mutate.Request{ClientMutationID: mutationID(901), Name: "createProject", Version: 1,
		Args: json.RawMessage(`{"project_id":"0193f000-0000-7000-8000-00000000a7b1","key":"AUT","name":"Automated"}`)})
	if err != nil || res.Status != "applied" {
		t.Fatalf("Submit = %+v, %v", res, err)
	}
	events, err := env.db.EventsAfter(t.Context(), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var found int
	for _, e := range events {
		if e.Mutation != nil && e.Mutation.ClientMutationID == mutationID(901) {
			found++
			if e.AutomationID != automation {
				t.Fatalf("%s automation_id = %q, want %q", e.Type, e.AutomationID, automation)
			}
			raw, _ := json.Marshal(wire.FromEvent(testWorkspaceID, e))
			if !strings.Contains(string(raw), `"automation_id":"`+automation+`"`) {
				t.Fatalf("wire event = %s, want automation_id", raw)
			}
		} else if e.AutomationID != "" {
			t.Fatalf("%s from another mutation has automation_id %q", e.Type, e.AutomationID)
		}
	}
	if found == 0 {
		t.Fatal("the mutation wrote no events")
	}

	// A request's own events carry none.
	wantApplied(t, env.asSession(t, testHumanID, "owner", "createLabel", map[string]any{"label_id": "0193f000-0000-7000-8000-00000000a7c1", "project_id": "0193f000-0000-7000-8000-00000000a7b1", "name": "bug", "color": "red"}))
	if got := env.lastEvent(t, "label.created").AutomationID; got != "" {
		t.Fatalf("a request's event has automation_id %q", got)
	}
}
