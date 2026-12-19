package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type projectUpdateListJSON struct {
	Updates    []wire.ProjectUpdate `json:"updates"`
	NextCursor *string              `json:"next_cursor"`
}

type projectUpdateCursor struct {
	CreatedAt time.Time `json:"c"`
	ID        string    `json:"i"`
}

// listProjectUpdates is GET /v1/projects/{projectId}/updates: the updates
// of a project the caller can see, newest first.
func (a *API) listProjectUpdates(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "projects:read")
	if !ok {
		return
	}
	projectID := r.PathValue("projectId")
	if !isUUID(projectID) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
		return
	}
	var after projectUpdateCursor
	limit, hasCursor, err := paging(r, &after)
	if err == nil && hasCursor && !isUUID(after.ID) {
		err = errBadCursor
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	var cursor *store.ProjectUpdateCursor
	if hasCursor {
		cursor = &store.ProjectUpdateCursor{CreatedAt: after.CreatedAt, ID: after.ID}
	}
	ws, _ := WorkspaceFrom(r.Context())
	updates, err := ws.DB.ListProjectUpdates(r.Context(), p.Viewer(a.opts.Clock.Now()), projectID, cursor, limit+1)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "list project updates", err)
		return
	}
	out := projectUpdateListJSON{Updates: []wire.ProjectUpdate{}}
	if len(updates) > limit {
		updates = updates[:limit]
		last := updates[limit-1]
		out.NextCursor = encodeCursor(r, projectUpdateCursor{CreatedAt: last.CreatedAt, ID: last.ID})
	}
	for _, u := range updates {
		out.Updates = append(out.Updates, wire.FromProjectUpdate(u))
	}
	writeJSON(w, http.StatusOK, out)
}
