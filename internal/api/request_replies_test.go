package api

import (
	"bytes"
	"net/http"
	"testing"
)

const (
	note1 = "0193a5e0-0000-7000-8000-00000000ff01"
	note2 = "0193a5e0-0000-7000-8000-00000000ff02"
)

// withRequest adds a support request from ada@example.com and returns a
// token of the admin that reads, writes and replies to requests.
func (e *itemsEnv) withRequest(t *testing.T, supportHandlers ...string) string {
	t.Helper()
	e.withIntakes(t, supportHandlers...)
	app := e.issue(t, filesAppActor, "", "requests:read", "requests:submit")
	decodeResult(t, e.sendAs(t, app, "submitRequest", submit(request1, message1, intake1, "ada@example.com", "Export is broken", "It fails.")))
	return e.issue(t, testHumanID, "", "requests:read", "requests:write", "requests:reply")
}

func TestRequests_ReplyAndState(t *testing.T) {
	env := newItemsEnv(t)
	team := env.withRequest(t)

	decodeResult(t, env.sendAs(t, team, "replyToRequest", map[string]any{"request_id": request1, "message_id": message2, "body_md": "Thanks, we're <i>on it</i>."}))
	added := env.lastEvent(t, "request.message_added")
	updated := env.lastEvent(t, "request.updated")
	if !bytes.Contains(added.Payload, []byte(`"out"`)) || bytes.Contains(added.Payload, []byte("Thanks")) || added.ActorID != testHumanID {
		t.Fatalf("request.message_added = %s by %s", added.Payload, added.ActorID)
	}
	if !bytes.Contains(updated.Payload, []byte(`"to": "waiting"`)) || updated.Seq < added.Seq {
		t.Fatalf("request.updated = %s", updated.Payload)
	}
	detail, _ := env.request(t, team, request1)
	if len(detail.Messages) != 2 || detail.Request.State != "waiting" {
		t.Fatalf("after the reply = %+v", detail)
	}
	if m := detail.Messages[1]; m.ID != message2 || m.Direction != "out" || m.AuthorActorID != testHumanID || m.BodyMD != "Thanks, we're on it." {
		t.Fatalf("reply = %+v", m)
	}

	// A reply can close the request.
	decodeResult(t, env.sendAs(t, team, "replyToRequest", map[string]any{"request_id": request1, "message_id": message3, "body_md": "Fixed.", "state": "closed"}))
	detail, _ = env.request(t, team, request1)
	if detail.Request.State != "closed" || detail.Request.ClosedAt == nil {
		t.Fatalf("after closing = %+v", detail.Request)
	}
	closedAt := *detail.Request.ClosedAt

	// Reopening keeps when it was last closed; the same state again
	// writes nothing.
	decodeResult(t, env.sendAs(t, team, "setRequestState", map[string]any{"request_id": request1, "state": "open"}))
	detail, _ = env.request(t, team, request1)
	if detail.Request.State != "open" || detail.Request.ClosedAt == nil || !detail.Request.ClosedAt.Equal(closedAt) {
		t.Fatalf("after reopening = %+v", detail.Request)
	}
	seq := env.headSeq(t)
	decodeResult(t, env.sendAs(t, team, "setRequestState", map[string]any{"request_id": request1, "state": "open"}))
	if env.headSeq(t) != seq {
		t.Fatal("setting the same state wrote an event")
	}
	assertProblem(t, env.sendAs(t, team, "setRequestState", map[string]any{"request_id": request1, "state": "new"}), 400, "mutation.args_invalid")

	// Replying needs requests:reply.
	noReply := env.issue(t, testHumanID, "", "requests:read", "requests:write")
	assertProblem(t, env.sendAs(t, noReply, "replyToRequest", map[string]any{"request_id": request1, "message_id": message4, "body_md": "Hi"}), 403, "permission.scope_missing")
	const nobody = "0193a5e0-0000-7000-8000-00000000f996"
	assertProblem(t, env.sendAs(t, team, "replyToRequest", map[string]any{"request_id": nobody, "message_id": message4, "body_md": "Hi"}), 404, "request.not_found")
	assertProblem(t, env.sendAs(t, team, "replyToRequest", map[string]any{"request_id": request1, "message_id": message2, "body_md": "Hi"}), 400, "mutation.id_conflict")
}

func TestRequests_Notes(t *testing.T) {
	env := newItemsEnv(t)
	team := env.withRequest(t)
	decodeResult(t, env.sendAs(t, team, "addRequestNote", map[string]any{"request_id": request1, "note_id": note1, "body_md": "Same as the bug from last week."}))
	ev := env.lastEvent(t, "request.note_added")
	if ev.Subject.ID != request1 || bytes.Contains(ev.Payload, []byte("bug")) || !bytes.Contains(ev.Payload, []byte(note1)) {
		t.Fatalf("request.note_added = %s", ev.Payload)
	}
	detail, _ := env.request(t, team, request1)
	if len(detail.Notes) != 1 || detail.Notes[0].ID != note1 || detail.Notes[0].AuthorActorID != testHumanID ||
		detail.Notes[0].BodyMD != "Same as the bug from last week." || detail.Request.State != "new" || len(detail.Messages) != 1 {
		t.Fatalf("after the note = %+v", detail)
	}
	assertProblem(t, env.sendAs(t, team, "addRequestNote", map[string]any{"request_id": request1, "note_id": note1, "body_md": "Again"}), 400, "mutation.id_conflict")
	assertProblem(t, env.sendAs(t, team, "addRequestNote", map[string]any{"request_id": request1, "note_id": note2, "body_md": "<b></b>"}), 400, "mutation.args_invalid")
}

func TestRequests_Assign(t *testing.T) {
	env := newItemsEnv(t)
	// Only the test's person handles the support intake.
	team := env.withRequest(t, testHumanID)
	detail, _ := env.request(t, team, request1)
	contact := detail.Request.Contact.ID

	tests := []struct {
		name     string
		assignee any
		status   int
		reason   string
	}{
		{"a member who isn't a handler", reviewerID, 422, "request.assignee_cannot_see"},
		{"the contact", contact, 422, "request.assignee_not_member"},
		{"an app", filesAppActor, 422, "request.assignee_not_member"},
		{"nobody known", "0193a5e0-0000-7000-8000-00000000f996", 422, "request.assignee_not_member"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.sendAs(t, team, "assignRequest", map[string]any{"request_id": request1, "assignee_actor_id": tt.assignee}), tt.status, tt.reason)
		})
	}

	decodeResult(t, env.sendAs(t, team, "assignRequest", map[string]any{"request_id": request1, "assignee_actor_id": testHumanID}))
	if ev := env.lastEvent(t, "request.updated"); !bytes.Contains(ev.Payload, []byte(`"from": null`)) || !bytes.Contains(ev.Payload, []byte(testHumanID)) {
		t.Fatalf("request.updated = %s", ev.Payload)
	}
	if got := env.requests(t, team, "?assignee_actor_id="+testHumanID); len(got) != 1 || got[0].AssigneeActorID == nil || *got[0].AssigneeActorID != testHumanID {
		t.Fatalf("assigned = %+v", got)
	}
	seq := env.headSeq(t)
	decodeResult(t, env.sendAs(t, team, "assignRequest", map[string]any{"request_id": request1, "assignee_actor_id": testHumanID}))
	if env.headSeq(t) != seq {
		t.Fatal("assigning the same assignee wrote an event")
	}

	// Once Grace handles the intake, she can take it.
	decodeResult(t, env.send(t, "updateIntake", map[string]any{"intake_id": intake1, "fields": map[string]any{"handler_actor_ids": []string{testHumanID, reviewerID}}}))
	decodeResult(t, env.sendAs(t, team, "assignRequest", map[string]any{"request_id": request1, "assignee_actor_id": reviewerID}))
	decodeResult(t, env.sendAs(t, team, "assignRequest", map[string]any{"request_id": request1, "assignee_actor_id": nil}))
	if ev := env.lastEvent(t, "request.updated"); !bytes.Contains(ev.Payload, []byte(`"to": null`)) {
		t.Fatalf("unassigning = %s", ev.Payload)
	}
	if got := env.requests(t, team, "?assignee_actor_id=none"); len(got) != 1 {
		t.Fatalf("unassigned = %+v", got)
	}
}

func TestRequests_AgentAutonomy(t *testing.T) {
	env := newItemsEnv(t)
	env.withRequest(t)
	env.withAgentClient(t)
	agent := env.issue(t, testAgentID, testHumanID, "requests:read", "requests:write", "requests:reply")
	reply := map[string]any{"request_id": request1, "message_id": message2, "body_md": "Hello"}
	env.setAutonomy(t, "auto_low_risk")
	decodeResult(t, env.sendAs(t, agent, "addRequestNote", map[string]any{"request_id": request1, "note_id": note1, "body_md": "Looks like a duplicate."}))
	assertProblem(t, env.sendAs(t, agent, "replyToRequest", reply), 403, "permission.denied")
	assertProblem(t, env.sendAs(t, agent, "setRequestState", map[string]any{"request_id": request1, "state": "closed"}), 403, "permission.denied")
	env.setAutonomy(t, "auto")
	if res := decodeResult(t, env.sendAs(t, agent, "replyToRequest", reply)); res.Status != "applied" {
		t.Fatalf("at autonomy auto = %+v", res)
	}
	if ev := env.lastEvent(t, "request.message_added"); ev.ActorID != testAgentID || ev.OnBehalfOfID != testHumanID {
		t.Fatalf("reply by %s for %s", ev.ActorID, ev.OnBehalfOfID)
	}
	detail, code := env.request(t, agent, request1)
	if code != http.StatusOK || detail.Messages[1].AuthorActorID != testAgentID {
		t.Fatalf("agent's reply = %d %+v", code, detail.Messages)
	}
}
