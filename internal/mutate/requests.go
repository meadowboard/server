package mutate

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
)

func requestSubject(r store.Request) store.Subject {
	return store.Subject{Kind: "request", ID: r.ID, ProjectID: r.ProjectID}
}

// requestSubmitted is the payload of request.submitted: ids and the
// state, never text (specs/requests.md, Events).
type requestSubmitted struct {
	Request struct {
		ID             string    `json:"id"`
		Number         int64     `json:"number"`
		IntakeID       string    `json:"intake_id"`
		ProjectID      string    `json:"project_id"`
		ContactActorID string    `json:"contact_actor_id"`
		Channel        string    `json:"channel"`
		State          string    `json:"state"`
		ReceivedAt     time.Time `json:"received_at"`
	} `json:"request"`
}

type requestMessageAdded struct {
	MessageID string `json:"message_id"`
	Direction string `json:"direction"`
}

// checkRequestBody normalises a message body and rejects one out of
// bounds once raw HTML is stripped.
func checkRequestBody(body *string, pointer string) error {
	*body = domain.NormalizeMarkdown(*body)
	if !domain.TextLengthBetween(*body, 1, 50000) {
		return InvalidArg(pointer)
	}
	return nil
}

// checkNewID rejects an id a row of table already has.
func checkNewID(ctx context.Context, m *Mutation, table, id, pointer string) error {
	if taken, err := m.Tx.EntityIDTaken(ctx, table, id); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: pointer}
	}
	return nil
}

// addRequestMessage stores a message and emits request.message_added.
func addRequestMessage(ctx context.Context, m *Mutation, r store.Request, msg store.RequestMessage) error {
	if err := m.Tx.InsertRequestMessage(ctx, msg); err != nil {
		return err
	}
	return m.Emit(ctx, "request.message_added", requestSubject(r), requestMessageAdded{MessageID: msg.ID, Direction: msg.Direction})
}

type submitRequestArgs struct {
	RequestID string `json:"request_id"`
	MessageID string `json:"message_id"`
	IntakeID  string `json:"intake_id"`
	Contact   struct {
		Email       string  `json:"email"`
		DisplayName *string `json:"display_name"`
		Locale      string  `json:"locale"`
	} `json:"contact"`
	Subject string `json:"subject"`
	BodyMD  string `json:"body_md"`
	Channel string `json:"channel"`
}

// submitRequest implements specs/mutations/submitRequest.md.
func submitRequest(ctx context.Context, m *Mutation) error {
	var a submitRequestArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	a.Subject = domain.NormalizeText(a.Subject)
	if !domain.TextLengthBetween(a.Subject, 1, 200) {
		return InvalidArg("/subject")
	}
	if err := checkRequestBody(&a.BodyMD, "/body_md"); err != nil {
		return err
	}
	email := strings.ToLower(strings.TrimSpace(a.Contact.Email))
	local, _, ok := strings.Cut(email, "@")
	if !ok || local == "" {
		return InvalidArg("/contact/email")
	}
	name := local
	if a.Contact.DisplayName != nil {
		name = domain.NormalizeText(*a.Contact.DisplayName)
		if !domain.TextLengthBetween(name, 1, 100) {
			return InvalidArg("/contact/display_name")
		}
	} else if r := []rune(name); len(r) > 100 {
		name = string(r[:100])
	}
	if a.Channel == "" {
		a.Channel = "api"
	}
	n, err := m.Tx.LockIntake(ctx, m.Caller.Viewer, a.IntakeID)
	if errors.Is(err, store.ErrNotFound) {
		return NotFound("intake")
	} else if err != nil {
		return err
	}
	if !n.Accepting {
		return m.Reject("intake.not_accepting")
	}
	if err := checkNewID(ctx, m, "requests", a.RequestID, "/request_id"); err != nil {
		return err
	}
	if err := checkNewID(ctx, m, "request_messages", a.MessageID, "/message_id"); err != nil {
		return err
	}
	locale := a.Contact.Locale
	if locale == "" {
		settings, err := m.DB.Settings(ctx)
		if err != nil {
			return err
		}
		locale = settings.DefaultLocale
	}
	contact, err := m.Tx.ContactForEmail(ctx, store.Contact{ActorID: m.NewID(), DisplayName: name, Email: email, Locale: locale}, m.Now)
	if err != nil {
		return err
	}
	number, err := m.Tx.NextRequestNumber(ctx)
	if err != nil {
		return err
	}
	r := store.Request{ID: a.RequestID, Number: number, IntakeID: n.ID, IntakeKind: n.Kind, ProjectID: n.ProjectID, Subject: a.Subject,
		Contact: contact, Channel: a.Channel, State: "new", ReceivedAt: m.Now, LastMessageAt: m.Now,
		CreatedBy: m.Caller.Actor.ID, CreatedAt: m.Now, UpdatedAt: m.Now, Version: 1}
	if err := m.Tx.InsertRequest(ctx, r); err != nil {
		return err
	}
	var p requestSubmitted
	p.Request.ID, p.Request.Number, p.Request.IntakeID, p.Request.ProjectID = r.ID, r.Number, r.IntakeID, r.ProjectID
	p.Request.ContactActorID, p.Request.Channel, p.Request.State = contact.ActorID, r.Channel, r.State
	p.Request.ReceivedAt = r.ReceivedAt
	if err := m.Emit(ctx, "request.submitted", requestSubject(r), p); err != nil {
		return err
	}
	return addRequestMessage(ctx, m, r, store.RequestMessage{ID: a.MessageID, RequestID: r.ID, Direction: "in",
		AuthorActorID: contact.ActorID, ActorID: m.Caller.Actor.ID, OnBehalfOfID: principalOf(m), BodyMD: a.BodyMD, CreatedAt: m.Now})
}

// addContactMessage implements specs/mutations/addContactMessage.md.
func addContactMessage(ctx context.Context, m *Mutation) error {
	var a struct {
		RequestID string `json:"request_id"`
		MessageID string `json:"message_id"`
		BodyMD    string `json:"body_md"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if err := checkRequestBody(&a.BodyMD, "/body_md"); err != nil {
		return err
	}
	r, err := m.Tx.LockRequest(ctx, m.Caller.Viewer, a.RequestID)
	if errors.Is(err, store.ErrNotFound) {
		return NotFound("request")
	} else if err != nil {
		return err
	}
	if err := checkNewID(ctx, m, "request_messages", a.MessageID, "/message_id"); err != nil {
		return err
	}
	if err := addRequestMessage(ctx, m, r, store.RequestMessage{ID: a.MessageID, RequestID: r.ID, Direction: "in",
		AuthorActorID: r.Contact.ActorID, ActorID: m.Caller.Actor.ID, OnBehalfOfID: principalOf(m), BodyMD: a.BodyMD, CreatedAt: m.Now}); err != nil {
		return err
	}
	if r.State != "waiting" && r.State != "closed" {
		return nil
	}
	version, err := m.Tx.UpdateRequestState(ctx, r.ID, "open", nil, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "request.updated", requestSubject(r), versionedChanges{
		Changes: map[string]fieldChange{"state": {From: r.State, To: "open"}}, Version: version})
}

// lockVisibleRequest locks a request the caller may see.
func lockVisibleRequest(ctx context.Context, m *Mutation, id string) (store.Request, error) {
	r, err := m.Tx.LockRequest(ctx, m.Caller.Viewer, id)
	if errors.Is(err, store.ErrNotFound) {
		return r, NotFound("request")
	}
	return r, err
}

// setState moves a request to state and emits request.updated, unless it
// is already in it. Closing sets closed_at; reopening keeps it.
func setState(ctx context.Context, m *Mutation, r store.Request, state string) error {
	if r.State == state {
		return nil
	}
	closedAt := r.ClosedAt
	if state == "closed" {
		closedAt = &m.Now
	}
	version, err := m.Tx.UpdateRequestState(ctx, r.ID, state, closedAt, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "request.updated", requestSubject(r), versionedChanges{
		Changes: map[string]fieldChange{"state": {From: r.State, To: state}}, Version: version})
}

// replyToRequest implements specs/mutations/replyToRequest.md.
func replyToRequest(ctx context.Context, m *Mutation) error {
	var a struct {
		RequestID string `json:"request_id"`
		MessageID string `json:"message_id"`
		BodyMD    string `json:"body_md"`
		State     string `json:"state"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if err := checkRequestBody(&a.BodyMD, "/body_md"); err != nil {
		return err
	}
	if a.State == "" {
		a.State = "waiting"
	}
	r, err := lockVisibleRequest(ctx, m, a.RequestID)
	if err != nil {
		return err
	}
	if err := checkNewID(ctx, m, "request_messages", a.MessageID, "/message_id"); err != nil {
		return err
	}
	if err := addRequestMessage(ctx, m, r, store.RequestMessage{ID: a.MessageID, RequestID: r.ID, Direction: "out",
		AuthorActorID: m.Caller.Actor.ID, ActorID: m.Caller.Actor.ID, OnBehalfOfID: principalOf(m), BodyMD: a.BodyMD, CreatedAt: m.Now}); err != nil {
		return err
	}
	return setState(ctx, m, r, a.State)
}

// addRequestNote implements specs/mutations/addRequestNote.md.
func addRequestNote(ctx context.Context, m *Mutation) error {
	var a struct {
		RequestID string `json:"request_id"`
		NoteID    string `json:"note_id"`
		BodyMD    string `json:"body_md"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if err := checkRequestBody(&a.BodyMD, "/body_md"); err != nil {
		return err
	}
	r, err := lockVisibleRequest(ctx, m, a.RequestID)
	if err != nil {
		return err
	}
	if err := checkNewID(ctx, m, "request_notes", a.NoteID, "/note_id"); err != nil {
		return err
	}
	if err := m.Tx.InsertRequestNote(ctx, store.RequestNote{ID: a.NoteID, RequestID: r.ID, AuthorActorID: m.Caller.Actor.ID,
		OnBehalfOfID: principalOf(m), BodyMD: a.BodyMD, CreatedAt: m.Now}); err != nil {
		return err
	}
	return m.Emit(ctx, "request.note_added", requestSubject(r), struct {
		NoteID string `json:"note_id"`
	}{a.NoteID})
}

// setRequestState implements specs/mutations/setRequestState.md.
func setRequestState(ctx context.Context, m *Mutation) error {
	var a struct {
		RequestID string `json:"request_id"`
		State     string `json:"state"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	r, err := lockVisibleRequest(ctx, m, a.RequestID)
	if err != nil {
		return err
	}
	return setState(ctx, m, r, a.State)
}

// assignRequest implements specs/mutations/assignRequest.md.
func assignRequest(ctx context.Context, m *Mutation) error {
	var a struct {
		RequestID       string  `json:"request_id"`
		AssigneeActorID *string `json:"assignee_actor_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	r, err := lockVisibleRequest(ctx, m, a.RequestID)
	if err != nil {
		return err
	}
	to := ""
	if a.AssigneeActorID != nil {
		to = *a.AssigneeActorID
	}
	if to == r.AssigneeActorID {
		return nil
	}
	if to != "" {
		if err := checkRequestAssignee(ctx, m, r, to); err != nil {
			return err
		}
	}
	version, err := m.Tx.UpdateRequestAssignee(ctx, r.ID, to, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "request.updated", requestSubject(r), versionedChanges{
		Changes: map[string]fieldChange{"assignee_actor_id": {From: optionalID(r.AssigneeActorID), To: optionalID(to)}}, Version: version})
}

// checkRequestAssignee rejects an assignee who isn't an active person or
// agent of the workspace, or who may not see the request.
func checkRequestAssignee(ctx context.Context, m *Mutation, r store.Request, id string) error {
	a, err := m.DB.GetActor(ctx, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (!memberActor(a) || (a.Kind != "human" && a.Kind != "agent"))) {
		return m.Reject("request.assignee_not_member")
	} else if err != nil {
		return err
	}
	role, err := m.RoleOf(ctx, a)
	if errors.Is(err, store.ErrNotFound) {
		return m.Reject("request.assignee_not_member")
	} else if err != nil {
		return err
	}
	v := store.Viewer{ActorID: a.ID, PrincipalID: a.ID, Role: role, AllScopes: a.Kind == "human", Now: m.Now}
	if a.Kind != "human" {
		// Agents see what their granted scopes allow.
		if v.Scopes, err = m.DB.GrantedScopes(ctx, a.ID); err != nil {
			return err
		}
	}
	if _, _, _, err := m.DB.GetRequest(ctx, v, r.ID); errors.Is(err, store.ErrNotFound) {
		return m.Reject("request.assignee_cannot_see")
	} else if err != nil {
		return err
	}
	return nil
}

// optionalID is id, or nil when it is empty.
func optionalID(id string) any {
	if id == "" {
		return nil
	}
	return id
}

// maxRequestItems is how many items a request may link to
// (specs/mutations/linkRequestItem.md).
const maxRequestItems = 20

// requestAndItem locks a request the caller may see and checks that it
// may see the item.
func requestAndItem(ctx context.Context, m *Mutation) (store.Request, string, error) {
	var a struct {
		RequestID string `json:"request_id"`
		ItemID    string `json:"item_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return store.Request{}, "", InvalidArg("")
	}
	r, err := lockVisibleRequest(ctx, m, a.RequestID)
	if err != nil {
		return r, "", err
	}
	v := m.Caller.Viewer
	if !v.AllScopes && !slices.Contains(v.Scopes, "items:read") {
		return r, "", NotFound("item")
	}
	if _, err := m.Tx.LockItem(ctx, v, a.ItemID); errors.Is(err, store.ErrNotFound) {
		return r, "", NotFound("item")
	} else if err != nil {
		return r, "", err
	}
	return r, a.ItemID, nil
}

type requestItemPayload struct {
	ItemID string `json:"item_id"`
}

// linkRequestItem implements specs/mutations/linkRequestItem.md.
func linkRequestItem(ctx context.Context, m *Mutation) error {
	r, item, err := requestAndItem(ctx, m)
	if err != nil {
		return err
	}
	if linked, err := m.Tx.RequestItemLinked(ctx, r.ID, item); err != nil || linked {
		return err
	}
	if n, err := m.Tx.CountRequestItems(ctx, r.ID); err != nil {
		return err
	} else if n >= maxRequestItems {
		return m.Reject("request.item_limit_reached")
	}
	added, err := m.Tx.LinkRequestItem(ctx, r.ID, item, m.Caller.Actor.ID, m.Now)
	if err != nil || !added {
		return err
	}
	return m.Emit(ctx, "request.item_linked", requestSubject(r), requestItemPayload{ItemID: item})
}

// unlinkRequestItem implements specs/mutations/unlinkRequestItem.md.
func unlinkRequestItem(ctx context.Context, m *Mutation) error {
	r, item, err := requestAndItem(ctx, m)
	if err != nil {
		return err
	}
	removed, err := m.Tx.UnlinkRequestItem(ctx, r.ID, item)
	if err != nil || !removed {
		return err
	}
	return m.Emit(ctx, "request.item_unlinked", requestSubject(r), requestItemPayload{ItemID: item})
}
