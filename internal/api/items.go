package api

import (
	"errors"
	"net/http"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type itemListJSON struct {
	Items      []wire.Item `json:"items"`
	NextCursor *string     `json:"next_cursor"`
}

type itemDetailJSON struct {
	Item        wire.Item         `json:"item"`
	Links       []wire.ItemLink   `json:"links"`
	Attachments []wire.Attachment `json:"attachments"`
}

type itemCursor struct {
	Rank   string `json:"r"`
	Number int    `json:"n"`
}

var statusCategories = map[string]bool{"backlog": true, "todo": true, "in_progress": true, "done": true, "cancelled": true}

func (a *API) listItems(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "items:read")
	if !ok {
		return
	}
	projectID := r.PathValue("projectId")
	if !isUUID(projectID) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
		return
	}
	var after itemCursor
	limit, hasCursor, err := paging(r, &after)
	q := r.URL.Query()
	f := store.ItemFilter{StatusID: q.Get("status"), StatusCategory: q.Get("status_category"), AssigneeID: q.Get("assignee"), LabelID: q.Get("label"), CycleID: q.Get("cycle")}
	for _, id := range []string{f.StatusID, f.AssigneeID, f.LabelID, f.CycleID} {
		if id != "" && !isUUID(id) {
			err = errBadPaging
		}
	}
	if f.StatusCategory != "" && !statusCategories[f.StatusCategory] {
		err = errBadPaging
	}
	if err != nil {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	v := p.Viewer(a.opts.Clock.Now())
	if _, err := ws.DB.GetProject(r.Context(), v, projectID); errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
		return
	} else if err != nil {
		a.internalError(w, r, "get project", err)
		return
	}
	var cursor *store.ItemCursor
	if hasCursor {
		cursor = &store.ItemCursor{Rank: after.Rank, Number: after.Number}
	}
	items, err := ws.DB.ListItems(r.Context(), v, projectID, f, cursor, limit+1)
	if err != nil {
		a.internalError(w, r, "list items", err)
		return
	}
	out := itemListJSON{Items: []wire.Item{}}
	if len(items) > limit {
		items = items[:limit]
		last := items[limit-1]
		out.NextCursor = encodeCursor(itemCursor{Rank: last.Rank, Number: last.Number})
	}
	for _, it := range items {
		out.Items = append(out.Items, wire.FromItem(it))
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) getItem(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "items:read")
	if !ok {
		return
	}
	id := r.PathValue("itemId")
	if !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "item.not_found")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	v := p.Viewer(a.opts.Clock.Now())
	it, err := ws.DB.GetItem(r.Context(), v, id)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "item.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "get item", err)
		return
	}
	links, err := ws.DB.ListItemLinks(r.Context(), v, id)
	if err != nil {
		a.internalError(w, r, "list item links", err)
		return
	}
	attachments, err := ws.DB.ListAttachments(r.Context(), v, id)
	if err != nil {
		a.internalError(w, r, "list attachments", err)
		return
	}
	out := itemDetailJSON{Item: wire.FromItem(it), Links: []wire.ItemLink{}, Attachments: []wire.Attachment{}}
	for _, l := range links {
		out.Links = append(out.Links, wire.ItemLink(l))
	}
	for _, at := range attachments {
		out.Attachments = append(out.Attachments, wire.FromAttachment(at))
	}
	writeJSON(w, http.StatusOK, out)
}
