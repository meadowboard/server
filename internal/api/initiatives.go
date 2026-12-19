package api

import (
	"net/http"

	"github.com/meadowboard/server/internal/wire"
)

type initiativeListJSON struct {
	Initiatives []wire.Initiative `json:"initiatives"`
}

// listInitiatives is GET /v1/initiatives: every initiative, by name, with
// the projects in it that the caller can see (specs/initiatives.md).
func (a *API) listInitiatives(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "projects:read")
	if !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	initiatives, err := ws.DB.ListInitiatives(r.Context(), p.Viewer(a.opts.Clock.Now()))
	if err != nil {
		a.internalError(w, r, "list initiatives", err)
		return
	}
	out := initiativeListJSON{Initiatives: []wire.Initiative{}}
	for _, in := range initiatives {
		out.Initiatives = append(out.Initiatives, wire.FromInitiative(in))
	}
	writeJSON(w, http.StatusOK, out)
}
