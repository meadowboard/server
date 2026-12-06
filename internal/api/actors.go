package api

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// maxActorIDs bounds the id filter of listActors.
const maxActorIDs = 100

// actorEntryJSON is the ActorListEntry schema.
type actorEntryJSON struct {
	wire.Actor
	Status string `json:"status"`
}

type actorListJSON struct {
	Actors     []actorEntryJSON `json:"actors"`
	NextCursor *string          `json:"next_cursor"`
}

type actorCursor struct {
	Name string `json:"n"`
	ID   string `json:"i"`
}

var actorKinds = map[string]bool{"human": true, "agent": true, "app": true}

// listActors is GET /v1/actors: the people, agents and apps the caller can
// see (specs/permissions.md, Actors), by display name. It needs
// members:read, or items:read when the request names ids, so that a sync
// client can resolve the actors its records refer to.
func (a *API) listActors(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, byID := q["id"]
	p, _ := PrincipalFrom(r.Context())
	allowed := p.Has("members:read") || (byID && p.Has("items:read"))
	if !allowed {
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "permission.scope_missing")
		return
	}
	var after actorCursor
	limit, hasCursor, err := paging(r, &after)
	if err == nil && hasCursor && !isUUID(after.ID) {
		err = errBadCursor
	}
	f := store.ActorFilter{Kind: q.Get("kind"), ProjectID: q.Get("project"), ItemID: q.Get("item")}
	if f.Kind != "" && !actorKinds[f.Kind] {
		err = errBadPaging
	}
	if f.ProjectID != "" && !isUUID(f.ProjectID) {
		err = errBadPaging
	}
	if f.ItemID != "" && !isUUID(f.ItemID) {
		err = errBadPaging
	}
	switch q.Get("include_disabled") {
	case "", "false":
	case "true":
		f.IncludeDisabled = true
	default:
		err = errBadPaging
	}
	if text, ok := q["q"]; ok {
		if n := utf8.RuneCountInString(text[0]); n < 1 || n > 100 {
			err = errBadPaging
		}
		f.Words = searchWords(text[0])
		if len(f.Words) > maxSearchWords {
			err = errBadPaging
		}
	}
	if byID {
		f.IDs = []string{}
		for _, v := range q["id"] {
			for id := range strings.SplitSeq(v, ",") {
				if !isUUID(id) {
					err = errBadPaging
				}
				f.IDs = append(f.IDs, id)
			}
		}
		if len(f.IDs) > maxActorIDs {
			err = errBadPaging
		}
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	// Who was given access to a restricted item is itself confidential.
	if f.ItemID != "" && !p.Has("confidential:read") {
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "permission.scope_missing")
		return
	}
	out := actorListJSON{Actors: []actorEntryJSON{}}
	if _, ok := q["q"]; ok && len(f.Words) == 0 {
		writeJSON(w, http.StatusOK, out) // nothing to match, such as punctuation only
		return
	}
	var cursor *store.ActorCursor
	if hasCursor {
		cursor = &store.ActorCursor{DisplayName: after.Name, ID: after.ID}
	}
	ws, _ := WorkspaceFrom(r.Context())
	actors, err := ws.DB.ListActors(r.Context(), p.Viewer(a.opts.Clock.Now()), f, cursor, limit+1)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
		return
	}
	if errors.Is(err, store.ErrItemNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "item.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "list actors", err)
		return
	}
	if len(actors) > limit {
		actors = actors[:limit]
		last := actors[limit-1]
		out.NextCursor = encodeCursor(r, actorCursor{Name: last.DisplayName, ID: last.ID})
	}
	for _, ac := range actors {
		out.Actors = append(out.Actors, actorEntryJSON{
			Actor:  wire.Actor{ID: ac.ID, Kind: ac.Kind, DisplayName: ac.DisplayName},
			Status: ac.Status,
		})
	}
	writeJSON(w, http.StatusOK, out)
}
