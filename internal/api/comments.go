package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type commentListJSON struct {
	Comments   []wire.Comment `json:"comments"`
	NextCursor *string        `json:"next_cursor"`
}

type commentCursor struct {
	CreatedAt time.Time `json:"c"`
	ID        string    `json:"i"`
}

// listComments is GET /v1/items/{itemId}/comments: the comments of an item
// the caller can see, oldest first.
func (a *API) listComments(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "comments:read")
	if !ok {
		return
	}
	itemID := r.PathValue("itemId")
	if !isUUID(itemID) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "item.not_found")
		return
	}
	var after commentCursor
	limit, hasCursor, err := paging(r, &after)
	if err == nil && hasCursor && !isUUID(after.ID) {
		err = errBadPaging
	}
	if err != nil {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return
	}
	var cursor *store.CommentCursor
	if hasCursor {
		cursor = &store.CommentCursor{CreatedAt: after.CreatedAt, ID: after.ID}
	}
	ws, _ := WorkspaceFrom(r.Context())
	comments, err := ws.DB.ListComments(r.Context(), p.Viewer(a.opts.Clock.Now()), itemID, cursor, limit+1)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "item.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "list comments", err)
		return
	}
	out := commentListJSON{Comments: []wire.Comment{}}
	if len(comments) > limit {
		comments = comments[:limit]
		last := comments[limit-1]
		out.NextCursor = encodeCursor(commentCursor{CreatedAt: last.CreatedAt, ID: last.ID})
	}
	for _, c := range comments {
		out.Comments = append(out.Comments, wire.FromComment(c))
	}
	writeJSON(w, http.StatusOK, out)
}
