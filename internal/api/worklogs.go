package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type worklogListJSON struct {
	Worklogs     []wire.Worklog `json:"worklogs"`
	TotalMinutes int64          `json:"total_minutes"`
	NextCursor   *string        `json:"next_cursor"`
}

type worklogCursor struct {
	SpentOn   string    `json:"d"`
	CreatedAt time.Time `json:"c"`
	ID        string    `json:"i"`
}

// listWorklogs is GET /v1/items/{itemId}/worklogs: the time logged on an
// item the caller can see, the latest day first, with the total.
func (a *API) listWorklogs(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "items:read")
	if !ok {
		return
	}
	itemID := r.PathValue("itemId")
	if !isUUID(itemID) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "item.not_found")
		return
	}
	var after worklogCursor
	limit, hasCursor, err := paging(r, &after)
	var spentOn time.Time
	if err == nil && hasCursor {
		var perr error
		spentOn, perr = time.Parse(time.DateOnly, after.SpentOn)
		if perr != nil || !isUUID(after.ID) {
			err = errBadCursor
		}
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	var cursor *store.WorklogCursor
	if hasCursor {
		cursor = &store.WorklogCursor{SpentOn: spentOn, CreatedAt: after.CreatedAt, ID: after.ID}
	}
	ws, _ := WorkspaceFrom(r.Context())
	logs, total, err := ws.DB.ListWorklogs(r.Context(), p.Viewer(a.opts.Clock.Now()), itemID, cursor, limit+1)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "item.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "list worklogs", err)
		return
	}
	out := worklogListJSON{Worklogs: []wire.Worklog{}, TotalMinutes: total}
	if len(logs) > limit {
		logs = logs[:limit]
		last := logs[limit-1]
		out.NextCursor = encodeCursor(r, worklogCursor{SpentOn: last.SpentOn.Format(time.DateOnly), CreatedAt: last.CreatedAt, ID: last.ID})
	}
	for _, l := range logs {
		out.Worklogs = append(out.Worklogs, wire.FromWorklog(l))
	}
	writeJSON(w, http.StatusOK, out)
}
