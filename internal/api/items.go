package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/store"
)

// itemJSON is the Item schema. Optional references are null, not omitted.
type itemJSON struct {
	ID              string   `json:"id"`
	ProjectID       string   `json:"project_id"`
	Number          int      `json:"number"`
	Title           string   `json:"title"`
	BodyMD          string   `json:"body_md"`
	StatusID        string   `json:"status_id"`
	Priority        int      `json:"priority"`
	AssigneeActorID *string  `json:"assignee_actor_id"`
	CycleID         *string  `json:"cycle_id"`
	ParentItemID    *string  `json:"parent_item_id"`
	LabelIDs        []string `json:"label_ids"`
	// CustomFields is always empty until setCustomFieldValue is implemented,
	// because nothing writes custom_field_values before that.
	CustomFields     map[string]map[string]any `json:"custom_fields"`
	Rank             string                    `json:"rank"`
	Confidential     bool                      `json:"confidential"`
	EmbargoUntil     *time.Time                `json:"embargo_until"`
	Version          int64                     `json:"version"`
	CreatedByActorID string                    `json:"created_by_actor_id"`
	CreatedAt        time.Time                 `json:"created_at"`
	UpdatedAt        time.Time                 `json:"updated_at"`
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func toItemJSON(it store.Item) itemJSON {
	labels := it.LabelIDs
	if labels == nil {
		labels = []string{}
	}
	return itemJSON{
		ID: it.ID, ProjectID: it.ProjectID, Number: it.Number, Title: it.Title, BodyMD: it.BodyMD, StatusID: it.StatusID,
		Priority: it.Priority, AssigneeActorID: nullable(it.AssigneeActorID), CycleID: nullable(it.CycleID),
		ParentItemID: nullable(it.ParentItemID), LabelIDs: labels, CustomFields: map[string]map[string]any{}, Rank: it.Rank, Confidential: it.Confidential,
		EmbargoUntil: it.EmbargoUntil, Version: it.Version, CreatedByActorID: it.CreatedBy, CreatedAt: it.CreatedAt, UpdatedAt: it.UpdatedAt,
	}
}

type itemLinkJSON struct {
	FromItemID string `json:"from_item_id"`
	ToItemID   string `json:"to_item_id"`
	Kind       string `json:"kind"`
}

type attachmentJSON struct {
	ID               string    `json:"id"`
	ItemID           string    `json:"item_id"`
	URL              string    `json:"url"`
	Name             string    `json:"name"`
	MIMEType         *string   `json:"mime_type"`
	PreviewURL       *string   `json:"preview_url"`
	SourceAppActorID *string   `json:"source_app_actor_id"`
	CreatedByActorID string    `json:"created_by_actor_id"`
	CreatedAt        time.Time `json:"created_at"`
}

type itemListJSON struct {
	Items      []itemJSON `json:"items"`
	NextCursor *string    `json:"next_cursor"`
}

type itemDetailJSON struct {
	Item        itemJSON         `json:"item"`
	Links       []itemLinkJSON   `json:"links"`
	Attachments []attachmentJSON `json:"attachments"`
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
	out := itemListJSON{Items: []itemJSON{}}
	if len(items) > limit {
		items = items[:limit]
		last := items[limit-1]
		out.NextCursor = encodeCursor(itemCursor{Rank: last.Rank, Number: last.Number})
	}
	for _, it := range items {
		out.Items = append(out.Items, toItemJSON(it))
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
	out := itemDetailJSON{Item: toItemJSON(it), Links: []itemLinkJSON{}, Attachments: []attachmentJSON{}}
	for _, l := range links {
		out.Links = append(out.Links, itemLinkJSON(l))
	}
	for _, at := range attachments {
		out.Attachments = append(out.Attachments, attachmentJSON{
			ID: at.ID, ItemID: at.ItemID, URL: at.URL, Name: at.Name, MIMEType: at.MIMEType, PreviewURL: at.PreviewURL,
			SourceAppActorID: at.SourceAppActorID, CreatedByActorID: at.CreatedBy, CreatedAt: at.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, out)
}
