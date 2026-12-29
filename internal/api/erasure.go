package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/meadowboard/server/internal/store"
)

type deletedContentJSON struct {
	Kind      string     `json:"kind"`
	ID        string     `json:"id"`
	ProjectID string     `json:"project_id"`
	ItemID    *string    `json:"item_id"`
	Reference string     `json:"reference"`
	Title     *string    `json:"title"`
	AuthorID  string     `json:"author_id"`
	DeletedAt time.Time  `json:"deleted_at"`
	DeletedBy string     `json:"deleted_by"`
	ErasedAt  *time.Time `json:"erased_at"`
	ErasedBy  *string    `json:"erased_by"`
	Held      bool       `json:"held"`
}

type deletedContentCursor struct {
	Seq int64 `json:"s"`
}

// listDeletedContent is GET /v1/deleted-content (specs/erasure.md).
func (a *API) listDeletedContent(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireSessionAdmin(w, r); !ok {
		return
	}
	var after deletedContentCursor
	limit, hasCursor, err := paging(r, &after)
	if err == nil && hasCursor && after.Seq < 1 {
		err = errBadCursor
	}
	q := r.URL.Query()
	filter := store.DeletedFilter{ProjectID: q.Get("project_id"), AuthorID: q.Get("author_id")}
	if (filter.ProjectID != "" && !isUUID(filter.ProjectID)) || (filter.AuthorID != "" && !isUUID(filter.AuthorID)) {
		err = errBadPaging
	}
	if s := q.Get("erased"); s != "" && err == nil {
		erased, parseErr := strconv.ParseBool(s)
		if parseErr != nil {
			err = errBadPaging
		}
		filter.Erased = &erased
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	list, err := ws.DB.ListDeletedContent(r.Context(), filter, after.Seq, limit+1)
	if err != nil {
		a.internalError(w, r, "list deleted content", err)
		return
	}
	out := struct {
		DeletedContent []deletedContentJSON `json:"deleted_content"`
		NextCursor     *string              `json:"next_cursor"`
	}{DeletedContent: []deletedContentJSON{}}
	if len(list) > limit {
		list = list[:limit]
		out.NextCursor = encodeCursor(r, deletedContentCursor{Seq: list[limit-1].Seq})
	}
	for _, d := range list {
		j := deletedContentJSON{Kind: d.Kind, ID: d.ID, ProjectID: d.ProjectID, ItemID: d.ItemID, Reference: d.Reference, Title: d.Title,
			AuthorID: d.AuthorID, DeletedAt: d.DeletedAt.UTC(), DeletedBy: d.DeletedBy, ErasedBy: d.ErasedBy, Held: d.Held}
		if d.ErasedAt != nil {
			at := d.ErasedAt.UTC()
			j.ErasedAt = &at
		}
		out.DeletedContent = append(out.DeletedContent, j)
	}
	writeJSON(w, http.StatusOK, out)
}

type erasureHoldJSON struct {
	ProjectID string    `json:"project_id"`
	HeldBy    string    `json:"held_by"`
	HeldAt    time.Time `json:"held_at"`
}

// listErasureHolds is GET /v1/erasure-holds (specs/erasure.md, Holds).
func (a *API) listErasureHolds(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireSessionAdmin(w, r); !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	holds, err := ws.DB.ListErasureHolds(r.Context())
	if err != nil {
		a.internalError(w, r, "list erasure holds", err)
		return
	}
	out := struct {
		Holds []erasureHoldJSON `json:"holds"`
	}{[]erasureHoldJSON{}}
	for _, h := range holds {
		out.Holds = append(out.Holds, erasureHoldJSON{ProjectID: h.ProjectID, HeldBy: h.HeldBy, HeldAt: h.HeldAt.UTC()})
	}
	writeJSON(w, http.StatusOK, out)
}
