package api

import (
	"errors"
	"net/http"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type viewListJSON struct {
	Views      []wire.View `json:"views"`
	NextCursor *string     `json:"next_cursor"`
}

type viewCursor struct {
	ID string `json:"id"`
}

func (c *viewCursor) valid() bool { return isUUID(c.ID) }

func (a *API) listViews(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireAnyScope(w, r, "projects:read", "items:read")
	if !ok {
		return
	}
	var after viewCursor
	limit, _, err := paging(r, &after)
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	q := r.URL.Query()
	f := store.ViewFilter{ScopeKind: q.Get("scope_kind"), ScopeID: q.Get("scope_id")}
	switch f.ScopeKind {
	case "", "workspace":
		ok = f.ScopeID == ""
	case "team", "project":
		ok = isUUID(f.ScopeID)
	default:
		ok = false
	}
	if !ok {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	views, err := ws.DB.ListViews(r.Context(), p.Viewer(a.opts.Clock.Now()), f, after.ID, limit+1)
	if err != nil {
		a.internalError(w, r, "list views", err)
		return
	}
	out := viewListJSON{Views: []wire.View{}}
	if len(views) > limit {
		views = views[:limit]
		out.NextCursor = encodeCursor(r, viewCursor{ID: views[limit-1].ID})
	}
	for _, v := range views {
		out.Views = append(out.Views, wire.FromView(v))
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) getView(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireAnyScope(w, r, "projects:read", "items:read")
	if !ok {
		return
	}
	id := r.PathValue("viewId")
	if !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "view.not_found")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	view, err := ws.DB.GetView(r.Context(), p.Viewer(a.opts.Clock.Now()), id)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "view.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "get view", err)
		return
	}
	writeJSON(w, http.StatusOK, wire.FromView(view))
}
