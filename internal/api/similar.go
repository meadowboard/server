package api

import (
	"context"
	"errors"
	"net/http"
	"unicode/utf8"

	"github.com/meadowboard/server/internal/events"
	"github.com/meadowboard/server/internal/models"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// ModelEmbedder computes embeddings. *models.Client implements it.
type ModelEmbedder interface {
	Embed(ctx context.Context, p models.Provider, texts []string) ([][]float32, error)
}

type similarItemJSON struct {
	Item  wire.Item `json:"item"`
	Score float64   `json:"score"`
}

// findSimilarItems is POST /v1/search/similar (specs/model-providers.md).
func (a *API) findSimilarItems(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "items:read")
	if !ok {
		return
	}
	in := struct {
		ItemID        *string  `json:"item_id"`
		Text          *string  `json:"text"`
		Project       *string  `json:"project"`
		IncludeClosed *bool    `json:"include_closed"`
		MinScore      *float64 `json:"min_score"`
		Limit         *int     `json:"limit"`
	}{}
	if !a.decodeJSONBody(w, r, &in, false) {
		return
	}
	bad := func(pointer string) {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", pointer)
	}
	switch {
	case (in.ItemID == nil) == (in.Text == nil):
		bad("")
		return
	case in.ItemID != nil && !isUUID(*in.ItemID):
		bad("/item_id")
		return
	case in.Text != nil && (utf8.RuneCountInString(*in.Text) < 1 || utf8.RuneCountInString(*in.Text) > 20000):
		bad("/text")
		return
	case in.Project != nil && !isUUID(*in.Project):
		bad("/project")
		return
	case in.MinScore != nil && (*in.MinScore < 0 || *in.MinScore > 1):
		bad("/min_score")
		return
	case in.Limit != nil && (*in.Limit < 1 || *in.Limit > 50):
		bad("/limit")
		return
	}
	q := store.SimilarQuery{IncludeClosed: true, MinScore: 0.75, Limit: 10}
	if in.IncludeClosed != nil {
		q.IncludeClosed = *in.IncludeClosed
	}
	if in.MinScore != nil {
		q.MinScore = *in.MinScore
	}
	if in.Limit != nil {
		q.Limit = *in.Limit
	}
	ws, _ := WorkspaceFrom(r.Context())
	v := p.Viewer(a.opts.Clock.Now())
	if in.Project != nil {
		q.ProjectID = *in.Project
		if _, err := ws.DB.GetProject(r.Context(), v, q.ProjectID); errors.Is(err, store.ErrNotFound) {
			writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
			return
		} else if err != nil {
			a.internalError(w, r, "get project", err)
			return
		}
	}
	var text string
	if in.ItemID != nil {
		it, err := ws.DB.GetItem(r.Context(), v, *in.ItemID)
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "item.not_found")
			return
		}
		if err != nil {
			a.internalError(w, r, "get item", err)
			return
		}
		q.ExcludeItemID, text = it.ID, events.EmbeddingText(it.Title, it.BodyMD)
	} else {
		text = *in.Text
	}

	unavailable := func() { writeProblem(w, r, a.opts.Messages, http.StatusConflict, "search.embeddings_unavailable") }
	provider, model, ok, err := events.EmbeddingProvider(r.Context(), ws.DB, a.opts.SecretKey, ws.ID)
	if err != nil {
		a.internalError(w, r, "read embedding provider", err)
		return
	}
	if !ok {
		unavailable()
		return
	}
	progress, err := ws.DB.EmbeddingProgress(r.Context(), model)
	if err != nil {
		a.internalError(w, r, "embedding progress", err)
		return
	}
	if progress.Other > 0 || (progress.Current == 0 && progress.Items > 0) {
		// Scores from different models can't be compared, so wait for the
		// re-embed; and with nothing embedded yet there is nothing to find.
		unavailable()
		return
	}
	q.Model = model
	// An item that is already embedded is compared by its stored vector;
	// anything else is embedded now and not stored.
	if in.ItemID != nil {
		if e, err := ws.DB.GetEmbedding(r.Context(), *in.ItemID, model); err == nil {
			q.Vector = e.Vector
		} else if !errors.Is(err, store.ErrNotFound) {
			a.internalError(w, r, "get embedding", err)
			return
		}
	}
	if q.Vector == nil {
		embedder := a.opts.Embedder
		if embedder == nil {
			embedder = &models.Client{}
		}
		vectors, err := embedder.Embed(r.Context(), provider, []string{text})
		if err != nil {
			if r.Context().Err() == nil {
				a.opts.Log.WarnContext(r.Context(), "embedding a search failed", "error", err)
			}
			unavailable()
			return
		}
		q.Vector = vectors[0]
		if !models.Normalize(q.Vector) {
			unavailable()
			return
		}
	}
	found, err := ws.DB.SimilarItems(r.Context(), v, q)
	if err != nil {
		a.internalError(w, r, "similar items", err)
		return
	}
	out := struct {
		Results []similarItemJSON `json:"results"`
		Model   string            `json:"model"`
	}{Results: []similarItemJSON{}, Model: provider.Model}
	for _, f := range found {
		out.Results = append(out.Results, similarItemJSON{Item: wire.FromItem(f.Item), Score: f.Score})
	}
	writeJSON(w, http.StatusOK, out)
}
