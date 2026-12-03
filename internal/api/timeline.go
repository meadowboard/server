package api

import (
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
}

// getItemTimeline is GET /v1/items/{itemId}/events: the audit timeline of
// an item the caller can see, newest first.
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
	if err == nil && hasCursor && before.Seq < 1 {
		err = errBadCursor
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	events, err := ws.DB.ItemTimeline(r.Context(), p.Viewer(a.opts.Clock.Now()), itemID, before.Seq, limit+1)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "item.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "item timeline", err)
		return
	}
	out := timelineJSON{Events: []wire.Event{}}
	if len(events) > limit {
		events = events[:limit]
		out.NextCursor = encodeCursor(r, timelineCursor{Seq: events[limit-1].Seq})
	}
	for _, e := range events {
		out.Events = append(out.Events, wire.FromEvent(ws.ID, e))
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
