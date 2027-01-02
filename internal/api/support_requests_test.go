package api

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

const (
	request1 = "0193a5e0-0000-7000-8000-00000000fd01"
	request2 = "0193a5e0-0000-7000-8000-00000000fd02"
	request3 = "0193a5e0-0000-7000-8000-00000000fd03"
	message1 = "0193a5e0-0000-7000-8000-00000000fe01"
	message2 = "0193a5e0-0000-7000-8000-00000000fe02"
	message3 = "0193a5e0-0000-7000-8000-00000000fe03"
	message4 = "0193a5e0-0000-7000-8000-00000000fe04"
)

type requestDetail struct {
	Request  wire.Request          `json:"request"`
	Messages []wire.RequestMessage `json:"messages"`
	Notes    []wire.RequestNote    `json:"notes"`
}

func (e *itemsEnv) requests(t *testing.T, token, query string) []wire.Request {
	t.Helper()
	var out struct {
		Requests   []wire.Request `json:"requests"`
		NextCursor *string        `json:"next_cursor"`
	}
	if code := e.getJSON(t, "/v1/requests"+query, token, &out); code != http.StatusOK {
		t.Fatalf("requests: status %d", code)
	}
	return out.Requests
}

func (e *itemsEnv) request(t *testing.T, token, id string) (requestDetail, int) {
	t.Helper()
	var out requestDetail
	code := e.getJSON(t, "/v1/requests/"+id, token, &out)
	return out, code
}

func submit(id, msg, intake, email, subject, body string) map[string]any {
	return map[string]any{"request_id": id, "message_id": msg, "intake_id": intake, "contact": map[string]any{"email": email},
		"subject": subject, "body_md": body, "channel": "email", "sender_authenticated": true}
}

// withIntakes makes the test's person an admin with a support intake in
// the workspace project and a security intake in the other one, and
// returns a token of theirs that reads requests.
func (e *itemsEnv) withIntakes(t *testing.T, supportHandlers ...string) string {
	t.Helper()
	e.withWorkflow(t)
	e.asAdmin()
	e.colleague(t)
	e.withApps(t)
	if supportHandlers == nil {
		supportHandlers = []string{}
	}
	decodeResult(t, e.send(t, "createIntake", map[string]any{"intake_id": intake1, "project_id": newProject, "kind": "support", "name": "Support", "key": "support",
		"handler_actor_ids": supportHandlers}))
	decodeResult(t, e.send(t, "createIntake", map[string]any{"intake_id": intake2, "project_id": otherProj, "kind": "security", "name": "Security", "key": "security"}))
	return e.issue(t, testHumanID, "", "requests:read", "projects:read", "items:read")
}

func TestRequests_SubmitAndRead(t *testing.T) {
	env := newItemsEnv(t)
	admin := env.withIntakes(t)
	app := env.issue(t, filesAppActor, "", "requests:read", "requests:submit")

	decodeResult(t, env.sendAs(t, app, "submitRequest", submit(request1, message1, intake1, "Ada.Lovelace@Example.com", "  Export is broken ", "It fails <i>with</i> **every** file.")))
	submitted := env.lastEvent(t, "request.submitted")
	added := env.lastEvent(t, "request.message_added")
	if submitted.Subject.Kind != "request" || submitted.Subject.ID != request1 || submitted.Subject.ProjectID != newProject || submitted.ActorID != filesAppActor {
		t.Fatalf("request.submitted = %+v", submitted)
	}
	if added.Subject.ID != request1 || added.Seq <= submitted.Seq {
		t.Fatalf("request.message_added = %+v", added)
	}
	// Events carry ids and states, never what the contact wrote or their
	// address.
	for _, ev := range []store.Event{submitted, added} {
		for _, text := range []string{"Export", "every", "lovelace", "Lovelace", "example.com"} {
			if bytes.Contains(ev.Payload, []byte(text)) {
				t.Fatalf("%s payload %s contains %q", ev.Type, ev.Payload, text)
			}
		}
	}

	list := env.requests(t, admin, "")
	if len(list) != 1 {
		t.Fatalf("requests = %+v", list)
	}
	r := list[0]
	if r.ID != request1 || r.Number != 1 || r.Ref != "R-1" || r.IntakeID != intake1 || r.ProjectID != newProject || r.Subject != "Export is broken" ||
		r.Channel != "email" || r.State != "new" || r.AssigneeActorID != nil || r.ClosedAt != nil || r.Version != 1 {
		t.Fatalf("request = %+v", r)
	}
	if c := r.Contact; c.Email != "ada.lovelace@example.com" || c.DisplayName != "ada.lovelace" || c.Locale == "" || c.ID == "" {
		t.Fatalf("contact = %+v", c)
	}
	detail, code := env.request(t, admin, request1)
	if code != http.StatusOK || len(detail.Messages) != 1 {
		t.Fatalf("detail = %d %+v", code, detail)
	}
	if m := detail.Messages[0]; m.ID != message1 || m.Direction != "in" || m.AuthorActorID != r.Contact.ID || m.BodyMD != "It fails with **every** file." {
		t.Fatalf("message = %+v", m)
	}

	// The same address is the same contact, in any intake; numbers go on.
	in := submit(request2, message2, intake1, "ada.lovelace@example.com", "Another one", "Hello")
	in["contact"] = map[string]any{"email": "ADA.LOVELACE@example.com", "display_name": "Someone else", "locale": "de"}
	decodeResult(t, env.sendAs(t, app, "submitRequest", in))
	second, _ := env.request(t, admin, request2)
	if second.Request.Number != 2 || second.Request.Contact != r.Contact {
		t.Fatalf("second request = %+v", second.Request)
	}
	if got := env.requests(t, admin, ""); len(got) != 2 || got[0].ID != request2 {
		t.Fatalf("newest first = %+v", got)
	}
	if got := env.requests(t, admin, "?limit=1"); len(got) != 1 || got[0].ID != request2 {
		t.Fatalf("first page = %+v", got)
	}

	// A later message from the contact keeps a new request new…
	decodeResult(t, env.sendAs(t, app, "addContactMessage", map[string]any{"request_id": request1, "message_id": message3, "body_md": "Any news?"}))
	env.lastEvent(t, "request.message_added")
	if detail, _ := env.request(t, admin, request1); len(detail.Messages) != 2 || detail.Messages[1].ID != message3 || detail.Request.State != "new" {
		t.Fatalf("after a second message = %+v", detail)
	}
	// …and reopens one that was waiting for them.
	ctx := context.Background()
	if err := env.db.InTx(ctx, func(tx *store.Tx) error {
		_, err := tx.UpdateRequestState(ctx, request1, "waiting", nil, env.clock.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	decodeResult(t, env.sendAs(t, app, "addContactMessage", map[string]any{"request_id": request1, "message_id": message4, "body_md": "Still broken."}))
	if ev := env.lastEvent(t, "request.updated"); ev.Subject.ID != request1 || !bytes.Contains(ev.Payload, []byte(`"from": "waiting"`)) {
		t.Fatalf("request.updated = %s", ev.Payload)
	}
	if got := env.requests(t, admin, "?state=open"); len(got) != 1 || got[0].ID != request1 {
		t.Fatalf("open requests = %+v", got)
	}
	if got := env.requests(t, admin, "?assignee_actor_id=none&intake_id="+intake1); len(got) != 2 {
		t.Fatalf("unassigned = %+v", got)
	}

	// Contacts are not members: listActors leaves them out.
	var actors struct {
		Actors []wire.Actor `json:"actors"`
	}
	if code := env.getJSON(t, "/v1/actors?limit=200", env.issue(t, testHumanID, "", "members:read"), &actors); code != http.StatusOK {
		t.Fatalf("actors: %d", code)
	}
	for _, a := range actors.Actors {
		if a.ID == r.Contact.ID {
			t.Fatalf("listActors lists the contact %+v", a)
		}
	}
	// Nor can they be given work.
	assertProblem(t, env.send(t, "updateIntake", map[string]any{"intake_id": intake1, "fields": map[string]any{"handler_actor_ids": []string{r.Contact.ID}}}), 422, "intake.handler_not_member")

	// An intake requests came through can't be deleted.
	assertProblem(t, env.send(t, "deleteIntake", map[string]any{"intake_id": intake1}), 422, "intake.has_requests")
}

func TestRequests_Rejections(t *testing.T) {
	env := newItemsEnv(t)
	env.withIntakes(t)
	app := env.issue(t, filesAppActor, "", "requests:read", "requests:submit")
	decodeResult(t, env.sendAs(t, app, "submitRequest", submit(request1, message1, intake1, "ada@example.com", "Hi", "Hello")))
	decodeResult(t, env.send(t, "createIntake", map[string]any{"intake_id": intake3, "project_id": newProject, "kind": "support", "name": "Closed", "key": "closed", "accepting": false}))
	const nobody = "0193a5e0-0000-7000-8000-00000000f996"

	tests := []struct {
		name     string
		token    string
		mutation string
		args     map[string]any
		status   int
		reason   string
	}{
		{"not accepting", app, "submitRequest", submit(request2, message2, intake3, "ada@example.com", "Hi", "Hello"), 422, "intake.not_accepting"},
		{"unknown intake", app, "submitRequest", submit(request2, message2, nobody, "ada@example.com", "Hi", "Hello"), 404, "intake.not_found"},
		{"blank subject", app, "submitRequest", submit(request2, message2, intake1, "ada@example.com", "   ", "Hello"), 400, "mutation.args_invalid"},
		{"only HTML", app, "submitRequest", submit(request2, message2, intake1, "ada@example.com", "Hi", "<b></b>"), 400, "mutation.args_invalid"},
		{"not an address", app, "submitRequest", submit(request2, message2, intake1, "ada", "Hi", "Hello"), 400, "mutation.args_invalid"},
		{"request id taken", app, "submitRequest", submit(request1, message2, intake1, "ada@example.com", "Hi", "Hello"), 400, "mutation.id_conflict"},
		{"message id taken", app, "submitRequest", submit(request2, message1, intake1, "ada@example.com", "Hi", "Hello"), 400, "mutation.id_conflict"},
		{"unknown request", app, "addContactMessage", map[string]any{"request_id": nobody, "message_id": message2, "body_md": "Hi"}, 404, "request.not_found"},
		{"without the scope", env.issue(t, filesAppActor, "", "requests:read"), "submitRequest", submit(request2, message2, intake1, "ada@example.com", "Hi", "Hello"), 403, "permission.scope_missing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.sendAs(t, tt.token, tt.mutation, tt.args), tt.status, tt.reason)
		})
	}
}

func TestRequests_WhoSees(t *testing.T) {
	env := newItemsEnv(t)
	admin := env.withIntakes(t, testHumanID)
	app := env.issue(t, filesAppActor, "", "requests:read", "requests:submit")
	other := env.issue(t, otherAppActor, "", "requests:read")
	grace := env.issue(t, reviewerID, "", "requests:read", "projects:read", "items:read")
	// A support intake without handlers.
	decodeResult(t, env.send(t, "createIntake", map[string]any{"intake_id": intake3, "project_id": newProject, "kind": "support", "name": "General", "key": "general"}))
	decodeResult(t, env.sendAs(t, app, "submitRequest", submit(request1, message1, intake1, "ada@example.com", "Handled", "Hello")))
	decodeResult(t, env.sendAs(t, app, "submitRequest", submit(request2, message2, intake2, "eve@example.com", "A vulnerability", "Hello")))
	decodeResult(t, env.sendAs(t, app, "submitRequest", submit(request3, message3, intake3, "bob@example.com", "Open to all", "Hello")))

	ids := func(rs []wire.Request) string {
		out := []string{}
		for _, r := range rs {
			out = append(out, r.ID)
		}
		return fmt.Sprint(out)
	}
	tests := []struct {
		name  string
		token string
		want  []string
	}{
		// Admins see all of them.
		{"admin", admin, []string{request3, request2, request1}},
		// Grace isn't a handler of the support intake, and security
		// reports need a handler or an admin.
		{"member", grace, []string{request3}},
		// Apps see support requests, never security reports.
		{"app", app, []string{request3, request1}},
		{"another app", other, []string{request3, request1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ids(env.requests(t, tt.token, "")); got != fmt.Sprint(tt.want) {
				t.Fatalf("sees %s, want %v", got, tt.want)
			}
			for _, id := range []string{request1, request2, request3} {
				_, code := env.request(t, tt.token, id)
				sees := slices.Contains(tt.want, id)
				if (code == http.StatusOK) != sees {
					t.Fatalf("getRequest %s = %d", id, code)
				}
				if types := env.feedTypes(t, tt.token, id); (len(types) == 2) != sees || (!sees && len(types) != 0) {
					t.Fatalf("feed of %s = %v", id, types)
				}
			}
		})
	}
	// Even an app acting for an admin doesn't see security reports.
	forAdmin := env.issue(t, filesAppActor, testHumanID, "requests:read")
	if got := ids(env.requests(t, forAdmin, "")); got != fmt.Sprint([]string{request3, request1}) {
		t.Fatalf("app for an admin sees %s", got)
	}
	// An app can't add to a report it can't see.
	assertProblem(t, env.sendAs(t, app, "addContactMessage", map[string]any{"request_id": request2, "message_id": message4, "body_md": "Hi"}), 404, "request.not_found")

	// Handlers see their intake's requests, also through their agents.
	decodeResult(t, env.send(t, "updateIntake", map[string]any{"intake_id": intake2, "fields": map[string]any{"handler_actor_ids": []string{reviewerID}}}))
	if got := ids(env.requests(t, grace, "")); got != fmt.Sprint([]string{request3, request2}) {
		t.Fatalf("handler sees %s", got)
	}

	// Without the scope, or as a guest, nothing.
	noScope := env.issue(t, reviewerID, "", "projects:read", "items:read")
	if code := env.getJSON(t, "/v1/requests", noScope, &struct{}{}); code != http.StatusForbidden {
		t.Fatalf("without requests:read: %d", code)
	}
	if types := env.feedTypes(t, noScope, request3); len(types) != 0 {
		t.Fatalf("feed without requests:read = %v", types)
	}
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "guest"}
	decodeResult(t, env.send(t, "addProjectMember", map[string]any{"project_id": newProject, "actor_id": reviewerID}))
	if got := env.requests(t, grace, ""); len(got) != 0 {
		t.Fatalf("a guest sees %+v", got)
	}
	if _, code := env.request(t, grace, request3); code != http.StatusNotFound {
		t.Fatalf("a guest gets %d", code)
	}
}
