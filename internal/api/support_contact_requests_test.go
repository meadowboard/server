package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const ownOrigin = "https://example.com"

// assertProblemDetail is assertProblem that also checks the detail.
func assertProblemDetail(t *testing.T, rec *httptest.ResponseRecorder, status int, reason, detail string) {
	t.Helper()
	body := rec.Body.String()
	assertProblem(t, rec, status, reason)
	var p Problem
	if err := json.Unmarshal([]byte(body), &p); err != nil || p.Detail != detail {
		t.Fatalf("detail = %q, want %q", p.Detail, detail)
	}
}

type supportRequestList struct {
	Requests []struct {
		ID     string `json:"id"`
		Number int64  `json:"number"`
		Intake struct {
			Key  string `json:"key"`
			Name string `json:"name"`
		} `json:"intake"`
		Subject string `json:"subject"`
		State   string `json:"state"`
	} `json:"requests"`
	NextCursor *string `json:"next_cursor"`
}

func (e *itemsEnv) supportRequests(t *testing.T, cookie string) supportRequestList {
	t.Helper()
	var out supportRequestList
	rec := e.supportDo(http.MethodGet, "/v1/support/requests", "", cookie, "")
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatalf("support requests = %d %s", rec.Code, rec.Body)
	}
	return out
}

type supportDetail struct {
	Request struct {
		ID    string `json:"id"`
		State string `json:"state"`
	} `json:"request"`
	Messages []struct {
		ID         string `json:"id"`
		Direction  string `json:"direction"`
		AuthorName string `json:"author_name"`
		BodyMD     string `json:"body_md"`
	} `json:"messages"`
}

func (e *itemsEnv) supportRequest(t *testing.T, cookie, id string) (supportDetail, string) {
	t.Helper()
	var out supportDetail
	rec := e.supportDo(http.MethodGet, "/v1/support/requests/"+id, "", cookie, "")
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatalf("support request = %d %s", rec.Code, rec.Body)
	}
	return out, rec.Body.String()
}

func sendBody(requestID, messageID, intake, subject, body string, extra ...string) string {
	out := `{"request_id":"` + requestID + `","message_id":"` + messageID + `","intake":"` + intake + `","subject":"` + subject + `","body_md":"` + body + `"`
	return out + strings.Join(extra, "") + `}`
}

func TestSupport_ContactRequests(t *testing.T) {
	env := newItemsEnv(t)
	mailer := env.withMail()
	env.withIntakes(t)
	ada := env.contactSignIn(t, mailer, "ada@example.com")

	if got := env.supportRequests(t, ada); len(got.Requests) != 0 {
		t.Fatalf("before the first request = %+v", got)
	}
	assertProblem(t, env.supportDo(http.MethodGet, "/v1/support/requests/"+request1, "", ada, ""), http.StatusNotFound, "request.not_found")

	// Writes need the workspace's own origin, valid fields and an intake
	// that takes submissions, and leave nothing behind otherwise.
	send := sendBody(request1, message1, "support", "Export is broken", "It fails <i>every</i> time.", `,"display_name":" Ada Lovelace "`)
	assertProblem(t, env.supportDo(http.MethodPost, "/v1/support/requests", send, ada, ""), http.StatusForbidden, "problem.forbidden")
	assertProblemDetail(t, env.supportDo(http.MethodPost, "/v1/support/requests", sendBody(request1, message1, "support", " ", "x"), ada, ownOrigin),
		http.StatusBadRequest, "mutation.args_invalid", "/subject")
	assertProblem(t, env.supportDo(http.MethodPost, "/v1/support/requests", sendBody(request1, message1, "sales", "Hi", "x"), ada, ownOrigin),
		http.StatusNotFound, "intake.not_found")
	if me := env.supportMe(t, ada); me.Contact != nil {
		t.Fatalf("a contact without a request: %+v", me.Contact)
	}

	head := env.headSeq(t)
	rec := env.supportDo(http.MethodPost, "/v1/support/requests", send, ada, ownOrigin, "Accept-Language", "de")
	if rec.Code != http.StatusAccepted || rec.Body.Len() != 0 {
		t.Fatalf("send = %d %s", rec.Code, rec.Body)
	}
	me := env.supportMe(t, ada)
	if me.Contact == nil || me.Contact.DisplayName != "Ada Lovelace" || me.Contact.Locale != "de" {
		t.Fatalf("contact = %+v", me.Contact)
	}
	submitted := env.lastEvent(t, "request.submitted")
	if submitted.Seq <= head || submitted.ActorID != me.Contact.ID || !strings.Contains(string(submitted.Payload), `"form"`) {
		t.Fatalf("request.submitted = %+v %s", submitted, submitted.Payload)
	}
	// Sending the same request again changes nothing.
	if rec := env.supportDo(http.MethodPost, "/v1/support/requests", send, ada, ownOrigin); rec.Code != http.StatusAccepted {
		t.Fatalf("resend = %d %s", rec.Code, rec.Body)
	}
	list := env.supportRequests(t, ada)
	if len(list.Requests) != 1 {
		t.Fatalf("requests = %+v", list)
	}
	if r := list.Requests[0]; r.ID != request1 || r.State != "open" || r.Intake.Key != "support" || r.Intake.Name != "Support" || r.Subject != "Export is broken" {
		t.Fatalf("request = %+v", r)
	}

	// The team sees it as sent from the form, and answers. The contact sees
	// the reply under the workspace's name, and never the note.
	team := env.issue(t, testHumanID, "", "requests:read", "requests:write", "requests:reply")
	detail, _ := env.request(t, team, request1)
	if detail.Request.Channel != "form" || detail.Request.State != "new" || detail.Request.Contact.Email != "ada@example.com" {
		t.Fatalf("the team's view = %+v", detail.Request)
	}
	decodeResult(t, env.sendAs(t, team, "addRequestNote", map[string]any{"request_id": request1, "note_id": message3, "body_md": "Internal: VIP"}))
	decodeResult(t, env.sendAs(t, team, "replyToRequest", map[string]any{"request_id": request1, "message_id": message2, "body_md": "We're on it."}))
	got, raw := env.supportRequest(t, ada, request1)
	if got.Request.State != "waiting" || len(got.Messages) != 2 || strings.Contains(raw, "VIP") || strings.Contains(raw, testHumanID) {
		t.Fatalf("the contact's view = %s", raw)
	}
	human, err := env.db.GetActor(t.Context(), testHumanID)
	if err != nil {
		t.Fatal(err)
	}
	if in, out := got.Messages[0], got.Messages[1]; in.AuthorName != "Ada Lovelace" || in.BodyMD != "It fails every time." ||
		out.Direction != "out" || out.AuthorName == "" || out.AuthorName == human.DisplayName {
		t.Fatalf("messages = %+v", got.Messages)
	}
	// With reply_name person, the contact sees who replied.
	decodeResult(t, env.send(t, "updateIntake", map[string]any{"intake_id": intake1, "fields": map[string]any{"reply_name": "person"}}))
	if got, _ := env.supportRequest(t, ada, request1); got.Messages[1].AuthorName != human.DisplayName {
		t.Fatalf("reply = %+v", got.Messages[1])
	}

	// A message from the contact reopens the request.
	msg := `{"message_id":"` + message4 + `","body_md":"Still broken."}`
	assertProblem(t, env.supportDo(http.MethodPost, "/v1/support/requests/"+request1+"/messages", msg, ada, ""), http.StatusForbidden, "problem.forbidden")
	if rec := env.supportDo(http.MethodPost, "/v1/support/requests/"+request1+"/messages", msg, ada, ownOrigin); rec.Code != http.StatusAccepted {
		t.Fatalf("message = %d %s", rec.Code, rec.Body)
	}
	if got, _ := env.supportRequest(t, ada, request1); got.Request.State != "open" || len(got.Messages) != 3 || got.Messages[2].ID != message4 {
		t.Fatalf("after the message = %+v", got)
	}
	if ev := env.lastEvent(t, "request.message_added"); ev.ActorID != me.Contact.ID {
		t.Fatalf("request.message_added by %s", ev.ActorID)
	}

	// Another contact sees none of it and can't write to it.
	bob := env.contactSignIn(t, mailer, "bob@example.com")
	if got := env.supportRequests(t, bob); len(got.Requests) != 0 {
		t.Fatalf("bob's requests = %+v", got)
	}
	assertProblem(t, env.supportDo(http.MethodGet, "/v1/support/requests/"+request1, "", bob, ""), http.StatusNotFound, "request.not_found")
	decodeResult(t, env.sendAs(t, env.issue(t, filesAppActor, "", "requests:read", "requests:submit"), "submitRequest",
		submit(request2, "0193a5e0-0000-7000-8000-00000000fe05", intake1, "bob@example.com", "Hi", "Hello")))
	assertProblem(t, env.supportDo(http.MethodPost, "/v1/support/requests/"+request1+"/messages", `{"message_id":"0193a5e0-0000-7000-8000-00000000fe06","body_md":"x"}`, bob, ownOrigin),
		http.StatusNotFound, "request.not_found")
	if got, _ := env.supportRequest(t, ada, request1); len(got.Messages) != 3 {
		t.Fatalf("bob wrote to ada's request: %+v", got.Messages)
	}

	// A contact may write to a security intake too; the team's admins see it.
	if rec := env.supportDo(http.MethodPost, "/v1/support/requests", sendBody(request3, "0193a5e0-0000-7000-8000-00000000fe07", "security", "XSS", "Details"), ada, ownOrigin); rec.Code != http.StatusAccepted {
		t.Fatalf("security report = %d %s", rec.Code, rec.Body)
	}
	if got := env.supportRequests(t, ada); len(got.Requests) != 2 || got.Requests[0].ID != request3 || got.Requests[0].Intake.Key != "security" {
		t.Fatalf("ada's requests = %+v", got)
	}

	// A closed intake takes nothing.
	decodeResult(t, env.send(t, "updateIntake", map[string]any{"intake_id": intake1, "fields": map[string]any{"accepting": false}}))
	assertProblem(t, env.supportDo(http.MethodPost, "/v1/support/requests", sendBody("0193a5e0-0000-7000-8000-00000000fd04", "0193a5e0-0000-7000-8000-00000000fe08", "support", "Hi", "x"), ada, ownOrigin),
		http.StatusUnprocessableEntity, "intake.not_accepting")
}

func TestSupport_ContactWritesBlockedAndForm(t *testing.T) {
	env := newItemsEnv(t)
	mailer := env.withMail()
	env.withRequest(t)
	team := env.issue(t, testHumanID, "", "requests:read", "requests:write")
	detail, _ := env.request(t, team, request1)
	ada := env.contactSignIn(t, mailer, "ada@example.com")

	// Only contacts send through the form.
	app := env.issue(t, filesAppActor, "", "requests:read", "requests:submit")
	body := submit(request2, message2, intake1, "bob@example.com", "Hi", "Hello")
	body["channel"] = "form"
	assertProblemDetail(t, env.sendAs(t, app, "submitRequest", body), http.StatusBadRequest, "mutation.args_invalid", "/channel")

	// A blocked contact's writes are taken and dropped.
	decodeResult(t, env.sendAs(t, team, "blockContact", map[string]any{"contact_actor_id": detail.Request.Contact.ID, "blocked": true}))
	head := env.headSeq(t)
	if rec := env.supportDo(http.MethodPost, "/v1/support/requests/"+request1+"/messages", `{"message_id":"`+message3+`","body_md":"Spam"}`, ada, ownOrigin); rec.Code != http.StatusAccepted {
		t.Fatalf("message = %d %s", rec.Code, rec.Body)
	}
	if rec := env.supportDo(http.MethodPost, "/v1/support/requests", sendBody(request3, message4, "support", "Spam", "Spam"), ada, ownOrigin); rec.Code != http.StatusAccepted {
		t.Fatalf("request = %d %s", rec.Code, rec.Body)
	}
	if env.headSeq(t) != head {
		t.Fatal("a blocked contact's writes made events")
	}
	if got := env.supportRequests(t, ada); len(got.Requests) != 1 {
		t.Fatalf("requests = %+v", got)
	}
}
