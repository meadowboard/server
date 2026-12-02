package api

import (
	"net/http"
	"strconv"

	"github.com/meadowboard/server/internal/wire"
)

const (
	defaultEventLimit = 100
	maxEventLimit     = 1000
)

type eventListJSON struct {
	Events    []wire.Event `json:"events"`
	NextAfter int64        `json:"next_after"`
}

// syncEvents is GET /v1/sync/events: the pull feed. It returns the events
// after a seq that the caller may receive now, in seq order, and the seq
// to pass as after next. Events the caller may not see are skipped, so
// next_after can be past the last returned event.
func (a *API) syncEvents(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	q := r.URL.Query()
	after, err := strconv.ParseInt(q.Get("after"), 10, 64)
	limit := defaultEventLimit
	if s := q.Get("limit"); s != "" && err == nil {
		limit, err = strconv.Atoi(s)
		if err == nil && (limit < 1 || limit > maxEventLimit) {
			err = errBadPaging
		}
	}
	if err != nil || after < 0 {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	events, next, err := ws.DB.VisibleEventsAfter(r.Context(), p.Viewer(a.opts.Clock.Now()), after, limit)
	if err != nil {
		a.internalError(w, r, "sync events", err)
		return
	}
	out := eventListJSON{Events: make([]wire.Event, 0, len(events)), NextAfter: next}
	for _, e := range events {
		out.Events = append(out.Events, wire.FromEvent(ws.ID, e))
	}
	writeJSON(w, http.StatusOK, out)
}
