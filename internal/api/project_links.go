package api

import (
	"errors"
	"net/http"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// listProjectLinks is GET /v1/projects/{projectId}/links: the links of a
// project the caller can see, oldest first. Not paged: a project has at
// most 50.
func (a *API) listProjectLinks(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "projects:read")
	if !ok {
		return
	}
	projectID := r.PathValue("projectId")
	if !isUUID(projectID) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	links, err := ws.DB.ListProjectLinks(r.Context(), p.Viewer(a.opts.Clock.Now()), projectID)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "list project links", err)
		return
	}
	out := struct {
		Links []wire.ProjectLink `json:"links"`
	}{Links: []wire.ProjectLink{}}
	for _, l := range links {
		out.Links = append(out.Links, wire.FromProjectLink(l))
	}
	writeJSON(w, http.StatusOK, out)
}
