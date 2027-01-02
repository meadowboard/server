package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/mutate"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
)

// A signed-in contact's own requests (specs/support-pages.md, Their
// requests).

type supportRequestJSON struct {
	ID     string `json:"id"`
	Number int64  `json:"number"`
	Intake struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	} `json:"intake"`
	Subject       string    `json:"subject"`
	State         string    `json:"state"`
	ReceivedAt    time.Time `json:"received_at"`
	LastMessageAt time.Time `json:"last_message_at"`
}

func supportRequest(r store.ContactRequest) supportRequestJSON {
	out := supportRequestJSON{ID: r.ID, Number: r.Number, Subject: r.Subject, State: r.State, ReceivedAt: r.ReceivedAt.UTC(), LastMessageAt: r.LastMessageAt.UTC()}
	out.Intake.Key, out.Intake.Name = r.IntakeKey, r.IntakeName
	if out.State == "new" {
		// The contact can't tell whether the team has looked yet.
		out.State = "open"
	}
	return out
}

type supportMessageJSON struct {
	ID         string    `json:"id"`
	Direction  string    `json:"direction"`
	AuthorName string    `json:"author_name"`
	BodyMD     string    `json:"body_md"`
	CreatedAt  time.Time `json:"created_at"`
}

// signedInContact returns the contact of a support session, or false
// when the address has none yet. ok is false when a response was
// written.
func (a *API) signedInContact(w http.ResponseWriter, r *http.Request) (c store.Contact, found, ok bool) {
	s, ok := a.contactSession(w, r)
	if !ok {
		return c, false, false
	}
	ws, _ := WorkspaceFrom(r.Context())
	c, err := ws.DB.ContactByEmail(r.Context(), s.Email)
	if errors.Is(err, store.ErrNotFound) {
		return store.Contact{Email: s.Email}, false, true
	}
	if err != nil {
		a.internalError(w, r, "read contact", err)
		return c, false, false
	}
	return c, true, true
}

// listSupportRequests is GET /v1/support/requests.
func (a *API) listSupportRequests(w http.ResponseWriter, r *http.Request) {
	c, found, ok := a.signedInContact(w, r)
	if !ok {
		return
	}
	var after requestCursor
	limit, hasCursor, err := paging(r, &after)
	if err == nil && hasCursor && !isUUID(after.ID) {
		err = errBadCursor
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	out := struct {
		Requests   []supportRequestJSON `json:"requests"`
		NextCursor *string              `json:"next_cursor"`
	}{Requests: []supportRequestJSON{}}
	if !found {
		writeJSON(w, http.StatusOK, out)
		return
	}
	var cursor *store.RequestCursor
	if hasCursor {
		cursor = &store.RequestCursor{ReceivedAt: after.ReceivedAt, ID: after.ID}
	}
	ws, _ := WorkspaceFrom(r.Context())
	list, err := ws.DB.ListContactRequests(r.Context(), c.ActorID, cursor, limit+1)
	if err != nil {
		a.internalError(w, r, "list contact requests", err)
		return
	}
	if len(list) > limit {
		list = list[:limit]
		last := list[limit-1]
		out.NextCursor = encodeCursor(r, requestCursor{ReceivedAt: last.ReceivedAt, ID: last.ID})
	}
	for _, rq := range list {
		out.Requests = append(out.Requests, supportRequest(rq))
	}
	writeJSON(w, http.StatusOK, out)
}

// getSupportRequest is GET /v1/support/requests/{requestId}.
func (a *API) getSupportRequest(w http.ResponseWriter, r *http.Request) {
	c, found, ok := a.signedInContact(w, r)
	if !ok {
		return
	}
	id := r.PathValue("requestId")
	if !found || !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "request.not_found")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	rq, msgs, err := ws.DB.GetContactRequest(r.Context(), c.ActorID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "request.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "get contact request", err)
		return
	}
	team := ws.Slug
	if rq.ReplyName == "workspace" {
		settings, err := ws.DB.Settings(r.Context())
		if err != nil {
			a.internalError(w, r, "read settings", err)
			return
		}
		if settings.Name != nil && *settings.Name != "" {
			team = *settings.Name
		}
	}
	out := struct {
		Request  supportRequestJSON   `json:"request"`
		Messages []supportMessageJSON `json:"messages"`
	}{Request: supportRequest(rq), Messages: []supportMessageJSON{}}
	for _, m := range msgs {
		name := m.AuthorName
		if m.Direction == "out" && rq.ReplyName == "workspace" {
			name = team
		}
		out.Messages = append(out.Messages, supportMessageJSON{ID: m.ID, Direction: m.Direction, AuthorName: name, BodyMD: m.BodyMD, CreatedAt: m.CreatedAt.UTC()})
	}
	writeJSON(w, http.StatusOK, out)
}

// sendSupportRequest is POST /v1/support/requests: submitRequest, with
// the contact as its actor.
func (a *API) sendSupportRequest(w http.ResponseWriter, r *http.Request) {
	c, found, ok := a.signedInContact(w, r)
	if !ok {
		return
	}
	var in struct {
		RequestID   string  `json:"request_id"`
		MessageID   string  `json:"message_id"`
		Intake      string  `json:"intake"`
		Subject     string  `json:"subject"`
		BodyMD      string  `json:"body_md"`
		DisplayName *string `json:"display_name"`
	}
	if !a.decodeJSONBody(w, r, &in, false) {
		return
	}
	// Checked before the contact is created, so a request that can't be
	// sent leaves nothing behind.
	for _, f := range []struct {
		ok      bool
		pointer string
	}{
		{isUUID(in.RequestID), "/request_id"},
		{isUUID(in.MessageID), "/message_id"},
		{domain.TextLengthBetween(domain.NormalizeText(in.Subject), 1, 200), "/subject"},
		{domain.TextLengthBetween(domain.NormalizeMarkdown(in.BodyMD), 1, 50000), "/body_md"},
		{in.DisplayName == nil || domain.TextLengthBetween(domain.NormalizeText(*in.DisplayName), 1, 100), "/display_name"},
	} {
		if !f.ok {
			writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "mutation.args_invalid", f.pointer)
			return
		}
	}
	ws, _ := WorkspaceFrom(r.Context())
	n, err := ws.DB.SupportIntake(r.Context(), in.Intake)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "intake.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "support intake", err)
		return
	}
	if !n.Accepting {
		writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "intake.not_accepting")
		return
	}
	if !found {
		if c, err = a.createContact(r, ws, c.Email, in.DisplayName); err != nil {
			a.internalError(w, r, "create contact", err)
			return
		}
	}
	args := map[string]any{"request_id": in.RequestID, "message_id": in.MessageID, "intake_id": n.ID, "contact": map[string]any{"email": c.Email},
		"subject": in.Subject, "body_md": in.BodyMD, "channel": "form"}
	a.submitAsContact(w, r, ws, c, in.MessageID, "submitRequest", args)
}

// sendSupportMessage is POST /v1/support/requests/{requestId}/messages:
// addContactMessage, with the contact as its actor.
func (a *API) sendSupportMessage(w http.ResponseWriter, r *http.Request) {
	c, found, ok := a.signedInContact(w, r)
	if !ok {
		return
	}
	var in struct {
		MessageID string `json:"message_id"`
		BodyMD    string `json:"body_md"`
	}
	if !a.decodeJSONBody(w, r, &in, false) {
		return
	}
	id := r.PathValue("requestId")
	if !found || !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "request.not_found")
		return
	}
	if !isUUID(in.MessageID) {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "mutation.args_invalid", "/message_id")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	a.submitAsContact(w, r, ws, c, in.MessageID, "addContactMessage", map[string]any{"request_id": id, "message_id": in.MessageID, "body_md": in.BodyMD})
}

// createContact creates the contact of a signed-in address, with its
// name and the language the browser asks for.
func (a *API) createContact(r *http.Request, ws Workspace, email string, name *string) (store.Contact, error) {
	settings, err := ws.DB.Settings(r.Context())
	if err != nil {
		return store.Contact{}, err
	}
	locale := settings.DefaultLocale
	if lang := r.Header.Get("Accept-Language"); lang != "" && a.opts.EmailText != nil {
		locale = a.opts.EmailText.Locale(lang)
	}
	display, _, _ := strings.Cut(email, "@")
	if runes := []rune(display); len(runes) > 100 {
		display = string(runes[:100])
	}
	if name != nil {
		display = domain.NormalizeText(*name)
	}
	return ws.DB.EnsureContact(r.Context(), store.Contact{ActorID: a.opts.IDs.NewID().String(), DisplayName: display, Email: email, Locale: locale},
		a.opts.Clock.Now())
}

// contactMutationID derives the idempotency key of a contact's write from
// the new message's id, so sending the same message again is a replay. It
// is a UUIDv8 (RFC 9562), which can't clash with a client's UUIDv7.
func contactMutationID(name, messageID string) string {
	sum := sha256.Sum256([]byte("support:" + name + ":" + messageID))
	sum[6] = sum[6]&0x0f | 0x80
	sum[8] = sum[8]&0x3f | 0x80
	h := hex.EncodeToString(sum[:16])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// submitAsContact runs a mutation with a contact as its actor, acting for
// themselves, and answers 202 unless it was rejected.
func (a *API) submitAsContact(w http.ResponseWriter, r *http.Request, ws Workspace, c store.Contact, id, name string, args map[string]any) {
	catalog, err := spec.Mutations()
	if err != nil {
		a.internalError(w, r, "load mutation catalogue", err)
		return
	}
	raw, err := json.Marshal(args)
	if err != nil {
		a.internalError(w, r, "encode mutation", err)
		return
	}
	now := a.opts.Clock.Now()
	caller := mutate.Caller{Actor: store.Actor{ID: c.ActorID, Kind: "contact", DisplayName: c.DisplayName, Status: "active"},
		Viewer: store.Viewer{ActorID: c.ActorID, PrincipalID: c.ActorID, Role: "contact", Scopes: []string{"requests:submit"}, Now: now}}
	ex := a.executor(ws, catalog)
	res, err := ex.Submit(r.Context(), caller, mutate.Request{ClientMutationID: contactMutationID(name, id), Name: name, Version: 1, Args: raw})
	if err != nil {
		a.internalError(w, r, "submit mutation", err)
		return
	}
	a.opts.Metrics.mutation(name, res.Status, true)
	if res.Seq > 0 {
		a.streams.notify(ws.ID)
	}
	if res.Status == "rejected" {
		writeProblemDetail(w, r, a.opts.Messages, res.HTTPStatus, res.ReasonKey, res.Detail)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
