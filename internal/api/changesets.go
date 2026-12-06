package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type changeSetListJSON struct {
	ChangeSets []wire.ChangeSet `json:"change_sets"`
	NextCursor *string          `json:"next_cursor"`
}

type changeSetCursor struct {
	CreatedAt time.Time `json:"c"`
	ID        string    `json:"i"`
}

var changeSetStatuses = map[string]bool{"": true, "open": true, "applied": true, "discarded": true}

// listChangeSets is GET /v1/change-sets: the change sets the caller can
// see, newest first (specs/change-sets.md).
func (a *API) listChangeSets(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireAnyScope(w, r, "config:propose", "projects:write")
	if !ok {
		return
	}
	status := r.URL.Query().Get("status")
	var after changeSetCursor
	limit, hasCursor, err := paging(r, &after)
	if err == nil && hasCursor && !isUUID(after.ID) {
		err = errBadCursor
	}
	if !changeSetStatuses[status] {
		err = errBadPaging
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	var cursor *store.ChangeSetCursor
	if hasCursor {
		cursor = &store.ChangeSetCursor{CreatedAt: after.CreatedAt, ID: after.ID}
	}
	ws, _ := WorkspaceFrom(r.Context())
	sets, err := ws.DB.ListChangeSets(r.Context(), p.Viewer(a.opts.Clock.Now()), status, cursor, limit+1)
	if err != nil {
		a.internalError(w, r, "list change sets", err)
		return
	}
	out := changeSetListJSON{ChangeSets: []wire.ChangeSet{}}
	if len(sets) > limit {
		sets = sets[:limit]
		last := sets[limit-1]
		out.NextCursor = encodeCursor(r, changeSetCursor{CreatedAt: last.CreatedAt, ID: last.ID})
	}
	for _, c := range sets {
		out.ChangeSets = append(out.ChangeSets, wire.FromChangeSet(c))
	}
	writeJSON(w, http.StatusOK, out)
}

// getChangeSet is GET /v1/change-sets/{changeSetId}: one change set the
// caller can see.
func (a *API) getChangeSet(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireAnyScope(w, r, "config:propose", "projects:write")
	if !ok {
		return
	}
	id := r.PathValue("changeSetId")
	if !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "change_set.not_found")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	c, err := ws.DB.GetChangeSet(r.Context(), p.Viewer(a.opts.Clock.Now()), id)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "change_set.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "get change set", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		ChangeSet wire.ChangeSet `json:"change_set"`
	}{wire.FromChangeSet(c)})
}
