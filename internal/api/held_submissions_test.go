package api

import (
	"bytes"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/wire"
)

func (e *itemsEnv) held(t *testing.T, token, query string) []wire.HeldSubmission {
	t.Helper()
	var out struct {
		HeldSubmissions []wire.HeldSubmission `json:"held_submissions"`
	}
	if code := e.getJSON(t, "/v1/held-submissions"+query, token, &out); code != http.StatusOK {
		t.Fatalf("held submissions: status %d", code)
	}
	return out.HeldSubmissions
}

func emailFrom(id, msg, intake, email string, authenticated bool) map[string]any {
	in := submit(id, msg, intake, email, "Help", "Please help.")
	in["sender_authenticated"] = authenticated
	return in
}

func TestHeld_UnauthenticatedEmail(t *testing.T) {
	env := newItemsEnv(t)
	env.withIntakes(t)
	team := env.issue(t, testHumanID, "", "requests:read", "requests:write", "items:read")
	app := env.issue(t, filesAppActor, "", "requests:read", "requests:submit")

	// Email whose sender isn't authenticated is held: no request, no event.
	seq := env.headSeq(t)
	if res := decodeResult(t, env.sendAs(t, app, "submitRequest", emailFrom(request1, message1, intake1, "Ada@example.com", false))); res.Status != "applied" {
		t.Fatalf("result = %+v", res)
	}
	if env.headSeq(t) != seq {
		t.Fatal("holding wrote an event")
	}
	if got := env.requests(t, team, ""); len(got) != 0 {
		t.Fatalf("requests = %+v", got)
	}
	held := env.held(t, team, "")
	if len(held) != 1 {
		t.Fatalf("held = %+v", held)
	}
	h := held[0]
	if h.ID != message1 || h.RequestID != request1 || !h.NewRequest || h.Reason != "unauthenticated" || h.Contact.Email != "ada@example.com" ||
		h.Subject != "Help" || h.BodyMD != "Please help." || h.Channel != "email" || h.ExpiresAt == nil || !h.ExpiresAt.Equal(h.ReceivedAt.Add(30*24*time.Hour)) {
		t.Fatalf("held submission = %+v", h)
	}
	// Email defaults to unauthenticated.
	in := submit(request2, message2, intake1, "bob@example.com", "Hi", "Hello")
	delete(in, "sender_authenticated")
	decodeResult(t, env.sendAs(t, app, "submitRequest", in))
	if got := env.held(t, team, "?intake_id="+intake1); len(got) != 2 {
		t.Fatalf("held = %+v", got)
	}

	// Accepting lets it in as it arrived, and can trust its sender.
	env.clock.Advance(time.Minute)
	decodeResult(t, env.sendAs(t, team, "acceptHeldSubmission", map[string]any{"held_submission_id": message1, "trust_sender": true}))
	submitted := env.lastEvent(t, "request.submitted")
	if submitted.ActorID != testHumanID || submitted.Subject.ID != request1 {
		t.Fatalf("request.submitted = %+v", submitted)
	}
	detail, code := env.request(t, team, request1)
	if code != http.StatusOK || !detail.Request.ReceivedAt.Equal(h.ReceivedAt) || !detail.Request.Contact.Trusted || len(detail.Messages) != 1 ||
		detail.Messages[0].ID != message1 || detail.Messages[0].BodyMD != "Please help." {
		t.Fatalf("accepted = %d %+v", code, detail)
	}
	if got := env.held(t, team, ""); len(got) != 1 || got[0].ID != message2 {
		t.Fatalf("held after accepting = %+v", got)
	}
	assertProblem(t, env.sendAs(t, team, "acceptHeldSubmission", map[string]any{"held_submission_id": message1}), 404, "held_submission.not_found")

	// A trusted sender's unauthenticated email goes straight in.
	decodeResult(t, env.sendAs(t, app, "submitRequest", emailFrom(request3, message3, intake1, "ada@example.com", false)))
	if _, code := env.request(t, team, request3); code != http.StatusOK {
		t.Fatalf("trusted sender's request: %d", code)
	}

	// Declining deletes it and logs only that it happened.
	decodeResult(t, env.sendAs(t, team, "declineHeldSubmission", map[string]any{"held_submission_id": message2}))
	declined := env.lastEvent(t, "held_submission.declined")
	if declined.Subject.Kind != "held_submission" || declined.Subject.ID != message2 || bytes.Contains(declined.Payload, []byte("bob")) || bytes.Contains(declined.Payload, []byte("Hello")) {
		t.Fatalf("held_submission.declined = %+v %s", declined.Subject, declined.Payload)
	}
	if types := env.feedTypes(t, team, message2); fmt.Sprint(types) != "[held_submission.declined]" {
		t.Fatalf("feed = %v", types)
	}
	if got := env.held(t, team, ""); len(got) != 0 {
		t.Fatalf("held after declining = %+v", got)
	}
	assertProblem(t, env.sendAs(t, team, "declineHeldSubmission", map[string]any{"held_submission_id": message2}), 404, "held_submission.not_found")
}

func TestHeld_Messages(t *testing.T) {
	env := newItemsEnv(t)
	env.withRequest(t)
	team := env.issue(t, testHumanID, "", "requests:read", "requests:write", "requests:reply")
	app := env.issue(t, filesAppActor, "", "requests:read", "requests:submit")
	decodeResult(t, env.sendAs(t, team, "setRequestState", map[string]any{"request_id": request1, "state": "closed"}))

	// A forged follow-up waits outside the conversation.
	decodeResult(t, env.sendAs(t, app, "addContactMessage", map[string]any{"request_id": request1, "message_id": message2, "body_md": "Reopen!", "sender_authenticated": false}))
	detail, _ := env.request(t, team, request1)
	if len(detail.Messages) != 1 || detail.Request.State != "closed" {
		t.Fatalf("after a held message = %+v", detail)
	}
	held := env.held(t, team, "")
	if len(held) != 1 || held[0].NewRequest || held[0].RequestID != request1 || held[0].Subject != "" || held[0].Contact.Email != "ada@example.com" {
		t.Fatalf("held = %+v", held)
	}
	decodeResult(t, env.sendAs(t, team, "acceptHeldSubmission", map[string]any{"held_submission_id": message2}))
	detail, _ = env.request(t, team, request1)
	if len(detail.Messages) != 2 || detail.Messages[1].ID != message2 || detail.Request.State != "open" || detail.Request.Contact.Trusted {
		t.Fatalf("after accepting = %+v", detail)
	}
}

func TestHeld_Limits(t *testing.T) {
	env := newItemsEnv(t)
	env.withIntakes(t)
	team := env.issue(t, testHumanID, "", "requests:read", "requests:write")
	app := env.issue(t, filesAppActor, "", "requests:read", "requests:submit")
	id := func(n int) string { return fmt.Sprintf("0193a5e0-0000-7000-8000-%012d", 930000+n) }
	// Ten submissions an hour from one address get in; the eleventh is held.
	for i := range 11 {
		decodeResult(t, env.sendAs(t, app, "submitRequest", submit(id(i), id(100+i), intake1, "ada@example.com", "Hi", "Hello")))
	}
	if got := env.requests(t, team, ""); len(got) != 10 {
		t.Fatalf("%d requests got in", len(got))
	}
	if held := env.held(t, team, ""); len(held) != 1 || held[0].Reason != "limit" || held[0].ID != id(110) {
		t.Fatalf("held = %+v", held)
	}
	// An hour later the address may write again.
	env.clock.Advance(61 * time.Minute)
	team = env.issue(t, testHumanID, "", "requests:read", "requests:write")
	app = env.issue(t, filesAppActor, "", "requests:read", "requests:submit")
	decodeResult(t, env.sendAs(t, app, "submitRequest", submit(id(11), id(111), intake1, "ada@example.com", "Hi", "Hello")))
	if got := env.requests(t, team, ""); len(got) != 11 {
		t.Fatalf("%d requests after an hour", len(got))
	}

	// Expired held submissions are hidden, then swept.
	env.clock.Advance(31 * 24 * time.Hour)
	team = env.issue(t, testHumanID, "", "requests:read", "requests:write")
	if held := env.held(t, team, ""); len(held) != 0 {
		t.Fatalf("expired but listed: %+v", held)
	}
	if n, err := env.db.DeleteExpiredHeldSubmissions(t.Context(), env.clock.Now()); err != nil || n != 1 {
		t.Fatalf("swept %d, %v", n, err)
	}
}

func TestHeld_SecurityReportsAndApps(t *testing.T) {
	env := newItemsEnv(t)
	env.withIntakes(t)
	team := env.issue(t, testHumanID, "", "requests:read", "requests:write")
	app := env.issue(t, filesAppActor, "", "requests:read", "requests:submit", "requests:write")
	grace := env.issue(t, reviewerID, "", "requests:read", "requests:write")
	decodeResult(t, env.sendAs(t, app, "submitRequest", emailFrom(request1, message1, intake2, "eve@example.com", false)))
	decodeResult(t, env.sendAs(t, app, "submitRequest", emailFrom(request2, message2, intake1, "bob@example.com", false)))

	// A held security report stays until a handler decides.
	held := env.held(t, team, "?intake_id="+intake2)
	if len(held) != 1 || held[0].ExpiresAt != nil {
		t.Fatalf("held report = %+v", held)
	}
	// Apps never see security reports, held or not; members see what they
	// may see of the intake's requests.
	if got := env.held(t, app, ""); len(got) != 1 || got[0].ID != message2 {
		t.Fatalf("the app sees %+v", got)
	}
	assertProblem(t, env.sendAs(t, app, "acceptHeldSubmission", map[string]any{"held_submission_id": message1}), 404, "held_submission.not_found")
	if got := env.held(t, grace, ""); len(got) != 1 || got[0].ID != message2 {
		t.Fatalf("grace sees %+v", got)
	}
	assertProblem(t, env.sendAs(t, grace, "declineHeldSubmission", map[string]any{"held_submission_id": message1}), 404, "held_submission.not_found")
	decodeResult(t, env.sendAs(t, team, "declineHeldSubmission", map[string]any{"held_submission_id": message1}))
	if types := env.feedTypes(t, grace, message1); len(types) != 0 {
		t.Fatalf("grace's feed of a declined report = %v", types)
	}
	if types := env.feedTypes(t, team, message1); len(types) != 1 {
		t.Fatalf("the admin's feed of a declined report = %v", types)
	}
}

func TestHeld_BlockContact(t *testing.T) {
	env := newItemsEnv(t)
	env.withRequest(t)
	team := env.issue(t, testHumanID, "", "requests:read", "requests:write")
	grace := env.issue(t, reviewerID, "", "requests:read", "requests:write")
	app := env.issue(t, filesAppActor, "", "requests:read", "requests:submit")
	detail, _ := env.request(t, team, request1)
	ada := detail.Request.Contact.ID
	decodeResult(t, env.sendAs(t, app, "addContactMessage", map[string]any{"request_id": request1, "message_id": message2, "body_md": "Spam", "sender_authenticated": false}))

	assertProblem(t, env.sendAs(t, grace, "blockContact", map[string]any{"contact_actor_id": ada, "blocked": true}), 403, "permission.denied")
	assertProblem(t, env.sendAs(t, team, "blockContact", map[string]any{"contact_actor_id": reviewerID, "blocked": true}), 404, "contact.not_found")
	decodeResult(t, env.sendAs(t, team, "blockContact", map[string]any{"contact_actor_id": ada, "blocked": true}))
	if ev := env.lastEvent(t, "contact.blocked"); ev.Subject.Kind != "contact" || ev.Subject.ID != ada {
		t.Fatalf("contact.blocked = %+v", ev.Subject)
	}
	if types := env.feedTypes(t, grace, ada); len(types) != 0 {
		t.Fatalf("a member's feed = %v", types)
	}
	// Their held submissions are gone, and whatever they send is dropped.
	if got := env.held(t, team, ""); len(got) != 0 {
		t.Fatalf("held = %+v", got)
	}
	seq := env.headSeq(t)
	if res := decodeResult(t, env.sendAs(t, app, "submitRequest", submit(request2, message3, intake1, "ada@example.com", "Again", "Hello"))); res.Status != "applied" {
		t.Fatalf("result = %+v", res)
	}
	decodeResult(t, env.sendAs(t, app, "addContactMessage", map[string]any{"request_id": request1, "message_id": message4, "body_md": "Hello?"}))
	if env.headSeq(t) != seq || len(env.held(t, team, "")) != 0 {
		t.Fatal("a blocked contact's submissions were kept")
	}
	if detail, _ := env.request(t, team, request1); !detail.Request.Contact.Blocked || len(detail.Messages) != 1 {
		t.Fatalf("after blocking = %+v", detail)
	}
	// Blocking again changes nothing; unblocking lets them in again.
	decodeResult(t, env.sendAs(t, team, "blockContact", map[string]any{"contact_actor_id": ada, "blocked": true}))
	if env.headSeq(t) != seq {
		t.Fatal("blocking again wrote an event")
	}
	decodeResult(t, env.sendAs(t, team, "blockContact", map[string]any{"contact_actor_id": ada, "blocked": false}))
	env.lastEvent(t, "contact.unblocked")
	decodeResult(t, env.sendAs(t, app, "submitRequest", submit(request3, "0193a5e0-0000-7000-8000-00000000fe09", intake1, "ada@example.com", "Back", "Hello")))
	if _, code := env.request(t, team, request3); code != http.StatusOK {
		t.Fatalf("after unblocking: %d", code)
	}
}
