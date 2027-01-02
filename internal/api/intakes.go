package api

import (
	"net/http"

	"github.com/meadowboard/server/internal/wire"
)

type intakeListJSON struct {
	Intakes []wire.Intake `json:"intakes"`
}

// listIntakes is GET /v1/intakes: the intakes of the projects the caller
// can see, by name (specs/intakes.md).
func (a *API) listIntakes(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "projects:read")
	if !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	intakes, err := ws.DB.ListIntakes(r.Context(), p.Viewer(a.opts.Clock.Now()))
	if err != nil {
		a.internalError(w, r, "list intakes", err)
		return
	}
	out := intakeListJSON{Intakes: []wire.Intake{}}
	for _, n := range intakes {
		out.Intakes = append(out.Intakes, wire.FromIntake(n))
	}
	writeJSON(w, http.StatusOK, out)
}
