package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type timelineJSON struct {
	Events     []wire.Event `json:"events"`
	NextCursor *string      `json:"next_cursor"`
}

type timelineCursor struct {
	Seq int64 `json:"s"`
	// History is set once the page reached the imported history.
	History *historyCursor `json:"h,omitempty"`
}

type historyCursor struct {
	At       time.Time `json:"a"`
	ImportID string    `json:"i"`
	Position int       `json:"p"`
}

// getItemTimeline is GET /v1/items/{itemId}/events: the audit timeline of
// an item the caller can see, newest first, followed by the history an
// import brought for it.
func (a *API) getItemTimeline(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "items:read")
	if !ok {
		return
	}
	itemID := r.PathValue("itemId")
	if !isUUID(itemID) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "item.not_found")
		return
	}
	var before timelineCursor
	limit, hasCursor, err := paging(r, &before)
	if err == nil && hasCursor && before.Seq < 1 && (before.History == nil || !isUUID(before.History.ImportID)) {
		err = errBadCursor
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	v := p.Viewer(a.opts.Clock.Now())
	notFound := func(err error) bool {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "item.not_found")
			return true
		}
		if err != nil {
			a.internalError(w, r, "item timeline", err)
			return true
		}
		return false
	}
	out := timelineJSON{Events: []wire.Event{}}
	var cursors []timelineCursor
	if before.History == nil {
		events, err := ws.DB.ItemTimeline(r.Context(), v, itemID, before.Seq, limit+1)
		if notFound(err) {
			return
		}
		for _, e := range events {
			out.Events = append(out.Events, wire.FromEvent(ws.ID, e))
			cursors = append(cursors, timelineCursor{Seq: e.Seq})
		}
	} else if _, err := ws.DB.GetItem(r.Context(), v, itemID); notFound(err) {
		return
	}
	if len(out.Events) <= limit {
		var after *store.HistoryCursor
		if h := before.History; h != nil {
			after = &store.HistoryCursor{OccurredAt: h.At, ImportID: h.ImportID, Position: h.Position}
		}
		history, err := ws.DB.ItemHistory(r.Context(), v, itemID, after, limit+1-len(out.Events))
		if notFound(err) {
			return
		}
		for _, h := range history {
			var e wire.Event
			if err := json.Unmarshal(h.Event, &e); err != nil {
				a.internalError(w, r, "item history", err)
				return
			}
			e.Imported, e.ImportID = true, h.ImportID
			out.Events = append(out.Events, e)
			cursors = append(cursors, timelineCursor{History: &historyCursor{At: h.OccurredAt, ImportID: h.ImportID, Position: h.Position}})
		}
	}
	if len(out.Events) > limit {
		out.Events = out.Events[:limit]
		out.NextCursor = encodeCursor(r, cursors[limit-1])
	}
	writeJSON(w, http.StatusOK, out)
}

type proposalListJSON struct {
	Proposals  []wire.Proposal `json:"proposals"`
	NextCursor *string         `json:"next_cursor"`
}

type proposalCursor struct {
	CreatedAt time.Time `json:"c"`
	ID        string    `json:"i"`
}

var proposalStatuses = map[string]bool{"": true, "open": true, "approved": true, "rejected": true, "conflict": true, "superseded": true}

// listProposals is GET /v1/proposals: the proposals the caller can see,
// newest first.
func (a *API) listProposals(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "items:read")
	if !ok {
		return
	}
	f := store.ProposalFilter{Status: r.URL.Query().Get("status"), ItemID: r.URL.Query().Get("item"), ProposerID: r.URL.Query().Get("proposer")}
	var after proposalCursor
	limit, hasCursor, err := paging(r, &after)
	if err == nil && hasCursor && !isUUID(after.ID) {
		err = errBadCursor
	}
	if !proposalStatuses[f.Status] || f.ItemID != "" && !isUUID(f.ItemID) || f.ProposerID != "" && !isUUID(f.ProposerID) {
		err = errBadPaging
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	var cursor *store.ProposalCursor
	if hasCursor {
		cursor = &store.ProposalCursor{CreatedAt: after.CreatedAt, ID: after.ID}
	}
	ws, _ := WorkspaceFrom(r.Context())
	proposals, err := ws.DB.ListProposals(r.Context(), p.Viewer(a.opts.Clock.Now()), f, cursor, limit+1)
	if err != nil {
		a.internalError(w, r, "list proposals", err)
		return
	}
	out := proposalListJSON{Proposals: []wire.Proposal{}}
	if len(proposals) > limit {
		proposals = proposals[:limit]
		last := proposals[limit-1]
		out.NextCursor = encodeCursor(r, proposalCursor{CreatedAt: last.CreatedAt, ID: last.ID})
	}
	for _, pr := range proposals {
		out.Proposals = append(out.Proposals, wire.FromProposal(pr))
	}
	writeJSON(w, http.StatusOK, out)
}

// getProposal is GET /v1/proposals/{proposalId}: one proposal the caller can
// see.
func (a *API) getProposal(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "items:read")
	if !ok {
		return
	}
	id := r.PathValue("proposalId")
	if !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "proposal.not_found")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	pr, err := ws.DB.GetProposal(r.Context(), p.Viewer(a.opts.Clock.Now()), id)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "proposal.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "get proposal", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Proposal wire.Proposal `json:"proposal"`
	}{wire.FromProposal(pr)})
}

type activityCursor struct {
	Seq int64 `json:"s"`
}

// getActorActivity is GET /v1/actors/{actorId}/events: the events an actor
// made that the caller may see, newest first, optionally only those about
// one project.
func (a *API) getActorActivity(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "items:read")
	if !ok {
		return
	}
	actorID := r.PathValue("actorId")
	if !isUUID(actorID) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "actor.not_found")
		return
	}
	projectID := r.URL.Query().Get("project")
	var before activityCursor
	limit, hasCursor, err := paging(r, &before)
	if err == nil && hasCursor && before.Seq < 1 {
		err = errBadCursor
	}
	if err == nil && projectID != "" && !isUUID(projectID) {
		err = errBadPaging
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	events, err := ws.DB.ActorActivity(r.Context(), p.Viewer(a.opts.Clock.Now()), actorID, projectID, before.Seq, limit+1)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "actor.not_found")
		return
	case errors.Is(err, store.ErrProjectNotFound):
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
		return
	case err != nil:
		a.internalError(w, r, "actor activity", err)
		return
	}
	out := timelineJSON{Events: []wire.Event{}}
	if len(events) > limit {
		events = events[:limit]
		out.NextCursor = encodeCursor(r, activityCursor{Seq: events[limit-1].Seq})
	}
	for _, e := range events {
		out.Events = append(out.Events, wire.FromEvent(ws.ID, e))
	}
	writeJSON(w, http.StatusOK, out)
}
