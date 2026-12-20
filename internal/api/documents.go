package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type documentListJSON struct {
	Documents  []wire.Document `json:"documents"`
	NextCursor *string         `json:"next_cursor"`
}

type documentCursor struct {
	UpdatedAt time.Time `json:"u"`
	ID        string    `json:"i"`
}

// listDocuments is GET /v1/projects/{projectId}/documents: the documents
// of a project the caller can see, most recently changed first.
func (a *API) listDocuments(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "projects:read")
	if !ok {
		return
	}
	projectID := r.PathValue("projectId")
	if !isUUID(projectID) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
		return
	}
	var after documentCursor
	limit, hasCursor, err := paging(r, &after)
	if err == nil && hasCursor && !isUUID(after.ID) {
		err = errBadCursor
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	var cursor *store.DocumentCursor
	if hasCursor {
		cursor = &store.DocumentCursor{UpdatedAt: after.UpdatedAt, ID: after.ID}
	}
	ws, _ := WorkspaceFrom(r.Context())
	docs, err := ws.DB.ListDocuments(r.Context(), p.Viewer(a.opts.Clock.Now()), projectID, cursor, limit+1)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "list documents", err)
		return
	}
	out := documentListJSON{Documents: []wire.Document{}}
	if len(docs) > limit {
		docs = docs[:limit]
		last := docs[limit-1]
		out.NextCursor = encodeCursor(r, documentCursor{UpdatedAt: last.UpdatedAt, ID: last.ID})
	}
	for _, d := range docs {
		out.Documents = append(out.Documents, wire.FromDocument(d))
	}
	writeJSON(w, http.StatusOK, out)
}

// getDocument is GET /v1/documents/{documentId}.
func (a *API) getDocument(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "projects:read")
	if !ok {
		return
	}
	id := r.PathValue("documentId")
	if !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "document.not_found")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	d, err := ws.DB.GetDocument(r.Context(), p.Viewer(a.opts.Clock.Now()), id)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "document.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "get document", err)
		return
	}
	writeJSON(w, http.StatusOK, wire.FromDocument(d))
}
