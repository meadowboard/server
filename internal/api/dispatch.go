package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/meadowboard/server/internal/mutate"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// nextItemCandidates is how many items claimNextItem tries before it
// reports that there is nothing to take; others may win the race for
// each.
const nextItemCandidates = 10

// nextItemJSON is the NextItem schema.
type nextItemJSON struct {
	Item   *wire.Item `json:"item"`
	Reason *string    `json:"reason"`
}

// claimNextItem is POST /v1/projects/{projectId}/next-item: claim the
// best item the caller may take next and return it (specs/dispatch.md).
func (a *API) claimNextItem(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "items:write")
	if !ok {
		return
	}
	var body struct {
		LabelIDs     []string `json:"label_ids"`
		LeaseMinutes *int     `json:"lease_minutes"`
	}
	if !a.decodeJSONBody(w, r, &body, true) {
		return
	}
	if len(body.LabelIDs) > 20 {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/label_ids")
		return
	}
	for _, id := range body.LabelIDs {
		if !isUUID(id) {
			writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/label_ids")
			return
		}
	}
	projectID := r.PathValue("projectId")
	if !isUUID(projectID) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	v := p.Viewer(a.opts.Clock.Now())
	project, err := ws.DB.GetProject(r.Context(), v, projectID)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "get project", err)
		return
	}
	if project.ArchivedAt != nil {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "project.archived")
		return
	}
	if full, err := ws.DB.ReviewFull(r.Context(), projectID); err != nil {
		a.internalError(w, r, "review full", err)
		return
	} else if full {
		reason := "review_full"
		writeJSON(w, http.StatusOK, nextItemJSON{Reason: &reason})
		return
	}
	ids, err := ws.DB.NextItemCandidates(r.Context(), v, projectID, p.Actor.ID, body.LabelIDs, v.Now, nextItemCandidates)
	if err != nil {
		a.internalError(w, r, "next item candidates", err)
		return
	}
	catalog, err := spec.Mutations()
	if err != nil {
		a.internalError(w, r, "load mutation catalogue", err)
		return
	}
	ex := a.executor(ws, catalog)
	for _, id := range ids {
		args, err := json.Marshal(map[string]any{"item_id": id, "lease_minutes": body.LeaseMinutes})
		if body.LeaseMinutes == nil {
			args, err = json.Marshal(map[string]any{"item_id": id})
		}
		if err != nil {
			a.internalError(w, r, "claim args", err)
			return
		}
		res, err := ex.Submit(r.Context(), mutate.Caller{Actor: p.Actor, Viewer: v},
			mutate.Request{ClientMutationID: a.opts.IDs.NewID().String(), Name: "claimItem", Version: 1, Args: args})
		if err != nil {
			a.internalError(w, r, "claim item", err)
			return
		}
		if res.Status == "rejected" && (res.ReasonKey == "item.claimed" || res.ReasonKey == "item.not_found") {
			continue // someone else took it, or it changed since it was picked
		}
		if res.Status != "applied" {
			writeProblemDetail(w, r, a.opts.Messages, res.HTTPStatus, res.ReasonKey, res.Detail)
			return
		}
		a.streams.notify(ws.ID)
		it, err := ws.DB.GetItem(r.Context(), v, id)
		if err != nil {
			a.internalError(w, r, "get claimed item", err)
			return
		}
		item := wire.FromItem(it)
		writeJSON(w, http.StatusOK, nextItemJSON{Item: &item})
		return
	}
	reason := "empty"
	writeJSON(w, http.StatusOK, nextItemJSON{Reason: &reason})
}
