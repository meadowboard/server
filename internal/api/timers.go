package api

import (
	"errors"
	"net/http"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// getTimer is GET /v1/timer: the running timer of the caller, or of the
// person an agent or app acts for (specs/time-tracking.md).
func (a *API) getTimer(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "items:read")
	if !ok {
		return
	}
	person := p.OnBehalfOfID
	if person == "" {
		person = p.Actor.ID
	}
	if p.Actor.Kind != "human" && person == p.Actor.ID {
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "permission.denied")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	t, err := ws.DB.GetWorkTimer(r.Context(), p.Viewer(a.opts.Clock.Now()), person)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		a.internalError(w, r, "get timer", err)
		return
	}
	var out struct {
		Timer *wire.WorkTimer `json:"timer"`
	}
	if err == nil && t.Visible {
		timer := wire.FromWorkTimer(t)
		out.Timer = &timer
	}
	writeJSON(w, http.StatusOK, out)
}
