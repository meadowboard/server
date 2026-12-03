package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
)

// itemsEnv has a project WEB created through createProject and a token
// that may do everything.
type itemsEnv struct {
	*testEnv
	token    string
	statuses map[string]string // category -> status id
	n        int
}

func newItemsEnv(t *testing.T) *itemsEnv {
	t.Helper()
	env := &itemsEnv{testEnv: newTestEnv(t), n: 100}
	env.token = env.issue(t, testHumanID, "", "projects:write", "projects:read", "items:write", "items:read", "confidential:read")
	decodeResult(t, env.mutate(t, env.token, createProjectBody(1, newProject, "WEB")))
	var detail projectDetailJSON
	_ = json.Unmarshal(env.get("/v1/projects/"+newProject, "Bearer "+env.token).Body.Bytes(), &detail)
	env.statuses = map[string]string{}
	for _, s := range detail.Statuses {
		env.statuses[s.Category] = s.ID
	}
	return env
}

func (e *itemsEnv) send(t *testing.T, name string, args map[string]any, base ...int64) *httptest.ResponseRecorder {
	t.Helper()
	e.n++
	body := map[string]any{"client_mutation_id": mutationID(e.n), "name": name, "version": 1, "args": args}
	if len(base) == 1 {
		body["base"] = map[string]any{"item_version": base[0]}
	}
	return e.mutate(t, e.token, body)
}

func (e *itemsEnv) item(t *testing.T, id string) itemDetailJSON {
	t.Helper()
	var d itemDetailJSON
	rec := e.get("/v1/items/"+id, "Bearer "+e.token)
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("get item = %d %s", rec.Code, rec.Body)
	}
	return d
}

func (e *itemsEnv) lastEvent(t *testing.T, eventType string) store.Event {
	t.Helper()
	events, err := e.db.EventsAfter(context.Background(), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type == eventType {
			catalog, _ := spec.Mutations()
			if err := catalog.ValidateEventPayload(eventType, events[i].Payload); err != nil {
				t.Fatalf("%s payload %s does not match the spec: %v", eventType, events[i].Payload, err)
			}
			return events[i]
		}
	}
	t.Fatalf("no %s event", eventType)
	return store.Event{}
}

const (
	item1 = "0193a5e0-0000-7000-8000-00000000f101"
	item2 = "0193a5e0-0000-7000-8000-00000000f102"
)

func TestCreateItem_AssignsNumberRankAndDefaultStatus(t *testing.T) {
	env := newItemsEnv(t)
	res := decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": " First ", "body_md": "Hi <b>there</b>"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "Second", "status_id": env.statuses["todo"], "priority": 2}))

	one, two := env.item(t, item1).Item, env.item(t, item2).Item
	if one.Number != 1 || one.Title != "First" || one.BodyMD != "Hi there" || one.StatusID != env.statuses["backlog"] || one.Version != 1 || one.CreatedByActorID != testHumanID {
		t.Fatalf("first item = %+v", one)
	}
	if two.Number != 2 || two.StatusID != env.statuses["todo"] || two.Priority != 2 || two.Rank <= one.Rank {
		t.Fatalf("second item = %+v (first rank %q)", two, one.Rank)
	}
	ev := env.lastEvent(t, "item.created")
	if ev.Subject.ID != item2 || ev.Subject.ProjectID != newProject || res.Seq >= ev.Seq {
		t.Fatalf("item.created = %+v", ev)
	}
}

func TestCreateItem_Rejections(t *testing.T) {
	env := newItemsEnv(t)
	other := "0193a5e0-0000-7000-8000-00000000f002"
	decodeResult(t, env.mutate(t, env.token, createProjectBody(2, other, "APP")))
	var otherDetail projectDetailJSON
	_ = json.Unmarshal(env.get("/v1/projects/"+other, "Bearer "+env.token).Body.Bytes(), &otherDetail)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": other, "title": "elsewhere"}))
	noConfidential := env.issue(t, testHumanID, "", "items:write")

	args := func(kv ...any) map[string]any {
		a := map[string]any{"item_id": item2, "project_id": newProject, "title": "x"}
		for i := 0; i+1 < len(kv); i += 2 {
			a[kv[i].(string)] = kv[i+1]
		}
		return a
	}
	tests := []struct {
		name   string
		args   map[string]any
		token  string
		status int
		reason string
	}{
		{"status of another project", args("status_id", otherDetail.Statuses[0].ID), "", 422, "status.not_in_project"},
		{"unknown status", args("status_id", "0193a5e0-0000-7000-8000-00000000f999"), "", 422, "status.not_in_project"},
		{"parent in another project", args("parent_item_id", item1), "", 422, "item.parent_not_found"},
		{"unknown label", args("label_ids", []any{"0193a5e0-0000-7000-8000-00000000f998"}), "", 422, "label.not_in_project"},
		{"unknown cycle", args("cycle_id", "0193a5e0-0000-7000-8000-00000000f997"), "", 422, "cycle.not_in_project"},
		{"assignee who is no actor", args("assignee_actor_id", "0193a5e0-0000-7000-8000-00000000f996"), "", 422, "assignee.not_member"},
		{"unknown project", args("project_id", "0193a5e0-0000-7000-8000-00000000f995"), "", 404, "project.not_found"},
		{"confidential without the scope", args("confidential", true), noConfidential, 403, "item.confidential_not_allowed"},
		{"id of an existing item", args("item_id", item1), "", 400, "mutation.id_conflict"},
		{"blank title", args("title", "   "), "", 400, "mutation.args_invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env.n++
			token := tt.token
			if token == "" {
				token = env.token
			}
			rec := env.mutate(t, token, map[string]any{"client_mutation_id": mutationID(env.n), "name": "createItem", "version": 1, "args": tt.args})
			assertProblem(t, rec, tt.status, tt.reason)
		})
	}

	now := env.clock.Now()
	if err := env.db.InTx(context.Background(), func(tx *store.Tx) error {
		_, err := tx.SetProjectArchived(context.Background(), other, &now, now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	assertProblem(t, env.send(t, "createItem", args("project_id", other)), 400, "project.archived")
}

func TestSetStatus_AppliesNoOpsAndConflicts(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x"}))

	grace := env.colleague(t)
	res := decodeResult(t, env.sendAs(t, grace, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["todo"]}, 1))
	ev := env.lastEvent(t, "item.updated")
	if res.Status != "applied" || ev.Seq != res.Seq || env.item(t, item1).Item.Version != 2 {
		t.Fatalf("result %+v, event %+v", res, ev)
	}
	// Setting the current status changes nothing, emits no event and
	// answers with the current seq.
	head, err := env.db.HeadSeq(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if again := decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["todo"]})); again.Seq != head {
		t.Fatalf("no-op seq = %d, want the head %d", again.Seq, head)
	}
	// A client that last saw version 1 conflicts on the status someone
	// else changed...
	conflict := decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}, 1))
	var current map[string]any
	_ = json.Unmarshal(conflict.Current, &current)
	if conflict.Status != "conflict" || current["status_id"] != env.statuses["todo"] {
		t.Fatalf("conflict = %+v, current %v", conflict, current)
	}
	// ...but not on the assignee, which nobody changed since.
	if r := decodeResult(t, env.send(t, "assign", map[string]any{"item_id": item1, "assignee_actor_id": testHumanID}, 1)); r.Status != "applied" {
		t.Fatalf("assign = %+v", r)
	}
	if env.item(t, item1).Item.StatusID != env.statuses["todo"] {
		t.Fatal("the conflicting setStatus changed the item")
	}
	assertProblem(t, env.send(t, "setStatus", map[string]any{"item_id": "0193a5e0-0000-7000-8000-00000000f999", "status_id": env.statuses["todo"]}), 404, "item.not_found")
}

func TestAssign_ChecksTheAssignee(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x"}))

	decodeResult(t, env.send(t, "assign", map[string]any{"item_id": item1, "assignee_actor_id": testHumanID}))
	ev := env.lastEvent(t, "item.updated")
	var p itemUpdatedJSON
	_ = json.Unmarshal(ev.Payload, &p)
	if p.Changes["assignee_actor_id"].To == nil || p.Changes["assignee_actor_id"].From != nil {
		t.Fatalf("payload = %s", ev.Payload)
	}
	decodeResult(t, env.send(t, "assign", map[string]any{"item_id": item1, "assignee_actor_id": nil}))
	if env.item(t, item1).Item.AssigneeActorID != nil {
		t.Fatal("unassign kept the assignee")
	}

	// A human whose membership ended, and a disabled actor, can't be assigned.
	const former, disabled = "0193a5e0-0000-7000-8000-00000000a003", "0193a5e0-0000-7000-8000-00000000a004"
	ctx := context.Background()
	err := env.db.InTx(ctx, func(tx *store.Tx) error {
		if err := tx.InsertActor(ctx, store.Actor{ID: former, Kind: "human", AccountID: "0193a5e0-0000-7000-8000-00000000b003", DisplayName: "Former", Status: "active"}, env.clock.Now()); err != nil {
			return err
		}
		return tx.InsertActor(ctx, store.Actor{ID: disabled, Kind: "human", AccountID: "0193a5e0-0000-7000-8000-00000000b004", DisplayName: "Off", Status: "disabled"}, env.clock.Now())
	})
	if err != nil {
		t.Fatal(err)
	}
	env.api.opts.Directory.(fakeDirectory)["role:0193a5e0-0000-7000-8000-00000000b004"] = store.WorkspaceBySlug{Status: "member"}
	for _, who := range []string{former, disabled} {
		assertProblem(t, env.send(t, "assign", map[string]any{"item_id": item1, "assignee_actor_id": who}), 422, "assignee.not_member")
	}
}

func TestAssign_AssigneeMustSeeTheItem(t *testing.T) {
	env := newItemsEnv(t)
	env.withAgentClient(t, "items:read") // the agent may not read confidential items
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x", "confidential": true}))
	assertProblem(t, env.send(t, "assign", map[string]any{"item_id": item1, "assignee_actor_id": testAgentID}), 422, "assignee.cannot_see_item")
}

type itemUpdatedJSON struct {
	Changes map[string]struct {
		From any `json:"from"`
		To   any `json:"to"`
	} `json:"changes"`
	Version int64 `json:"version"`
}

func TestItemMutations_GuestsCanOnlyComment(t *testing.T) {
	env := newItemsEnv(t)
	// A private project its creator stays a member of, also as a guest.
	const private = "0193a5e0-0000-7000-8000-00000000f003"
	body := createProjectBody(2, private, "PRV")
	body["args"].(map[string]any)["visibility"] = "private"
	decodeResult(t, env.mutate(t, env.token, body))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": private, "title": "x"}))
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "guest"}

	env.item(t, item1) // still visible
	assertProblem(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": private, "title": "y"}), 403, "permission.denied")
	assertProblem(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}), 403, "permission.denied")
	assertProblem(t, env.send(t, "assign", map[string]any{"item_id": item1, "assignee_actor_id": nil}), 403, "permission.denied")
	// Commenting is allowed.
	writer := env.token
	env.token = env.issue(t, testHumanID, "", "comments:write")
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": "0193a5e0-0000-7000-8000-00000000f501", "item_id": item1, "body_md": "hi"}))
	env.token = writer
	// A project the guest can't see is still not found.
	assertProblem(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "y"}), 404, "project.not_found")
}

// colleague adds a second workspace member and returns a token for them,
// for tests that need a change made by someone else.
func (e *itemsEnv) colleague(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	if err := e.db.InTx(ctx, func(tx *store.Tx) error {
		return tx.InsertActor(ctx, store.Actor{ID: reviewerID, Kind: "human", AccountID: reviewerAccount, DisplayName: "Grace", Status: "active"}, e.clock.Now())
	}); err != nil {
		t.Fatal(err)
	}
	e.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "member"}
	return e.issue(t, reviewerID, "", "items:read", "items:write")
}

// sendAs is send with another actor's token.
func (e *itemsEnv) sendAs(t *testing.T, token, name string, args map[string]any, base ...int64) *httptest.ResponseRecorder {
	t.Helper()
	e.n++
	body := map[string]any{"client_mutation_id": mutationID(e.n), "name": name, "version": 1, "args": args}
	if len(base) == 1 {
		body["base"] = map[string]any{"item_version": base[0]}
	}
	return e.mutate(t, token, body)
}

// An app is judged by the scopes it was granted, like an agent.
func TestAssign_AppWithConfidentialReadCanBeAssigned(t *testing.T) {
	env := newItemsEnv(t)
	const reader, blind = "0193a5e0-0000-7000-8000-00000000a011", "0193a5e0-0000-7000-8000-00000000a012"
	ctx := context.Background()
	err := env.db.InTx(ctx, func(tx *store.Tx) error {
		for id, scopes := range map[string][]string{reader: {"items:read", "confidential:read"}, blind: {"items:read"}} {
			if err := tx.InsertActor(ctx, store.Actor{ID: id, Kind: "app", DisplayName: id, Status: "active"}, env.clock.Now()); err != nil {
				return err
			}
			if err := tx.InsertApp(ctx, store.InstalledApp{ActorID: id, AppKey: "com.example." + id[len(id)-4:], Manifest: json.RawMessage(`{"id": "com.example.` + id[len(id)-4:] + `"}`)}, testHumanID, scopes, env.clock.Now()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x", "confidential": true}))
	assertProblem(t, env.send(t, "assign", map[string]any{"item_id": item1, "assignee_actor_id": blind}), 422, "assignee.cannot_see_item")
	if r := decodeResult(t, env.send(t, "assign", map[string]any{"item_id": item1, "assignee_actor_id": reader})); r.Status != "applied" {
		t.Fatalf("result = %+v", r)
	}
}

// createItem reports an assignee who could not see the new item as such.
func TestCreateItem_AssigneeMustSeeTheItem(t *testing.T) {
	env := newItemsEnv(t)
	env.withAgentClient(t, "items:read")
	assertProblem(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x",
		"confidential": true, "assignee_actor_id": testAgentID}), 422, "assignee.cannot_see_item")
}
