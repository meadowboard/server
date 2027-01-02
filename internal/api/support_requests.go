package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type requestListJSON struct {
	Requests   []wire.Request `json:"requests"`
	NextCursor *string        `json:"next_cursor"`
}

type requestCursor struct {
	ReceivedAt time.Time `json:"r"`
	ID         string    `json:"i"`
}

var requestStates = map[string]bool{"": true, "new": true, "open": true, "waiting": true, "closed": true}

// listRequests is GET /v1/requests: the requests the caller may see,
// newest first (specs/requests.md).
func (a *API) listRequests(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "requests:read")
	if !ok {
		return
	}
	query := r.URL.Query()
	f := store.RequestFilter{State: query.Get("state"), IntakeID: query.Get("intake_id"), ItemID: query.Get("item_id")}
	if as := query.Get("assignee_actor_id"); as == "none" {
		f.Unassigned = true
	} else {
		f.AssigneeActorID = as
	}
	var after requestCursor
	limit, hasCursor, err := paging(r, &after)
	if err == nil && hasCursor && !isUUID(after.ID) {
		err = errBadCursor
	}
	if !requestStates[f.State] || f.IntakeID != "" && !isUUID(f.IntakeID) || f.ItemID != "" && !isUUID(f.ItemID) || f.AssigneeActorID != "" && !isUUID(f.AssigneeActorID) {
		err = errBadPaging
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	var cursor *store.RequestCursor
	if hasCursor {
		cursor = &store.RequestCursor{ReceivedAt: after.ReceivedAt, ID: after.ID}
	}
	ws, _ := WorkspaceFrom(r.Context())
	requests, err := ws.DB.ListRequests(r.Context(), p.Viewer(a.opts.Clock.Now()), f, cursor, limit+1)
	if err != nil {
		a.internalError(w, r, "list requests", err)
		return
	}
	out := requestListJSON{Requests: []wire.Request{}}
	if len(requests) > limit {
		requests = requests[:limit]
		last := requests[limit-1]
		out.NextCursor = encodeCursor(r, requestCursor{ReceivedAt: last.ReceivedAt, ID: last.ID})
	}
	for _, rq := range requests {
		out.Requests = append(out.Requests, wire.FromRequest(rq))
	}
	writeJSON(w, http.StatusOK, out)
}

type requestDetailJSON struct {
	Request  wire.Request          `json:"request"`
	Messages []wire.RequestMessage `json:"messages"`
	Notes    []wire.RequestNote    `json:"notes"`
}

// getRequest is GET /v1/requests/{requestId}: a request the caller may
// see, with its messages.
func (a *API) getRequest(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "requests:read")
	if !ok {
		return
	}
	id := r.PathValue("requestId")
	if !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "request.not_found")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	rq, msgs, notes, err := ws.DB.GetRequest(r.Context(), p.Viewer(a.opts.Clock.Now()), id)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "request.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "get request", err)
		return
	}
	out := requestDetailJSON{Request: wire.FromRequest(rq), Messages: []wire.RequestMessage{}, Notes: []wire.RequestNote{}}
	for _, m := range msgs {
		out.Messages = append(out.Messages, wire.FromRequestMessage(m))
	}
	for _, n := range notes {
		out.Notes = append(out.Notes, wire.FromRequestNote(n))
	}
	writeJSON(w, http.StatusOK, out)
}

type heldListJSON struct {
	HeldSubmissions []wire.HeldSubmission `json:"held_submissions"`
	NextCursor      *string               `json:"next_cursor"`
}

// listHeldSubmissions is GET /v1/held-submissions: the held submissions
// of the intakes whose requests the caller may see, newest first
// (specs/requests.md, Held submissions).
func (a *API) listHeldSubmissions(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "requests:read")
	if !ok {
		return
	}
	intakeID := r.URL.Query().Get("intake_id")
	var after requestCursor
	limit, hasCursor, err := paging(r, &after)
	if err == nil && hasCursor && !isUUID(after.ID) {
		err = errBadCursor
	}
	if intakeID != "" && !isUUID(intakeID) {
		err = errBadPaging
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	var cursor *store.HeldCursor
	if hasCursor {
		cursor = &store.HeldCursor{ReceivedAt: after.ReceivedAt, ID: after.ID}
	}
	ws, _ := WorkspaceFrom(r.Context())
	held, err := ws.DB.ListHeldSubmissions(r.Context(), p.Viewer(a.opts.Clock.Now()), intakeID, cursor, limit+1)
	if err != nil {
		a.internalError(w, r, "list held submissions", err)
		return
	}
	out := heldListJSON{HeldSubmissions: []wire.HeldSubmission{}}
	if len(held) > limit {
		held = held[:limit]
		last := held[limit-1]
		out.NextCursor = encodeCursor(r, requestCursor{ReceivedAt: last.ReceivedAt, ID: last.ID})
	}
	for _, h := range held {
		out.HeldSubmissions = append(out.HeldSubmissions, wire.FromHeldSubmission(h))
	}
	writeJSON(w, http.StatusOK, out)
}
