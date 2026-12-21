package api

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"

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
	Watching    *bool             `json:"watching,omitempty"`
}

type itemCursor struct {
	Rank   string `json:"r"`
	Number int    `json:"n"`
}

// valid rejects forged positions: cursors are not signed.
func (c *itemCursor) valid() bool { return validText(c.Rank) }

var statusCategories = map[string]bool{"backlog": true, "todo": true, "in_progress": true, "review": true, "done": true, "cancelled": true}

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
	f := store.ItemFilter{StatusID: q.Get("status"), StatusCategory: q.Get("status_category"), AssigneeID: q.Get("assignee"), LabelID: q.Get("label"), CycleID: q.Get("cycle"), ReleaseID: q.Get("release")}
	for _, id := range []string{f.StatusID, f.AssigneeID, f.LabelID, f.CycleID, f.ReleaseID} {
		if id != "" && !isUUID(id) {
			err = errBadPaging
		}
	}
	if f.StatusCategory != "" && !statusCategories[f.StatusCategory] {
		err = errBadPaging
	}
	if err != nil {
		a.pagingProblem(w, r, err)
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
		out.NextCursor = encodeCursor(r, itemCursor{Rank: last.Rank, Number: last.Number})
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
	a.writeItemDetail(w, r, ws, v, it, err)
}

// itemRef matches an item reference such as MDW-12: a project key, a hyphen
// and an item number.
var itemRef = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9]{1,9})-([1-9][0-9]{0,8})$`)

// getItemByRef is GET /v1/item-refs/{ref}: the item that holds a
// reference such as MDW-12 now.
func (a *API) getItemByRef(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "items:read")
	if !ok {
		return
	}
	m := itemRef.FindStringSubmatch(r.PathValue("ref"))
	if m == nil {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "item.not_found")
		return
	}
	number, _ := strconv.Atoi(m[2])
	ws, _ := WorkspaceFrom(r.Context())
	v := p.Viewer(a.opts.Clock.Now())
	it, err := ws.DB.GetItemByRef(r.Context(), v, m[1], number)
	a.writeItemDetail(w, r, ws, v, it, err)
}

// writeItemDetail answers with an item and the links and attachments the
// viewer can see, or with the problem for err.
func (a *API) writeItemDetail(w http.ResponseWriter, r *http.Request, ws Workspace, v store.Viewer, it store.Item, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "item.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "get item", err)
		return
	}
	id := it.ID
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
	if p, _ := PrincipalFrom(r.Context()); p.Actor.Kind == "human" {
		watching, err := ws.DB.IsWatching(r.Context(), id, p.Actor.ID)
		if err != nil {
			a.internalError(w, r, "read item watch", err)
			return
		}
		out.Watching = &watching
	}
	writeJSON(w, http.StatusOK, out)
}
