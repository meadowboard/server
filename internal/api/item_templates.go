package api

import (
	"errors"
	"net/http"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type itemTemplateListJSON struct {
	Templates []wire.ItemTemplate `json:"templates"`
}

// listItemTemplates is GET /v1/projects/{projectId}/templates: the item
// templates of a project the caller can see, by name.
func (a *API) listItemTemplates(w http.ResponseWriter, r *http.Request) {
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
	templates, err := ws.DB.ListItemTemplates(r.Context(), p.Viewer(a.opts.Clock.Now()), projectID)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "list item templates", err)
		return
	}
	out := itemTemplateListJSON{Templates: []wire.ItemTemplate{}}
	for _, t := range templates {
		out.Templates = append(out.Templates, wire.FromItemTemplate(t))
	}
	writeJSON(w, http.StatusOK, out)
}
