package api

import (
	"errors"
	"net/http"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type teamListJSON struct {
	Teams      []wire.Team `json:"teams"`
	NextCursor *string     `json:"next_cursor"`
}

type teamCursor struct {
	Key string `json:"k"`
}

// valid rejects forged positions: cursors are not signed.
func (c *teamCursor) valid() bool { return validText(c.Key) }

func (a *API) listTeams(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "projects:read")
	if !ok {
		return
	}
	var after teamCursor
	limit, _, err := paging(r, &after)
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	teams, err := ws.DB.ListTeams(r.Context(), p.Viewer(a.opts.Clock.Now()), after.Key, limit+1)
	if err != nil {
		a.internalError(w, r, "list teams", err)
		return
	}
	out := teamListJSON{Teams: []wire.Team{}}
	if len(teams) > limit {
		teams = teams[:limit]
		out.NextCursor = encodeCursor(r, teamCursor{Key: teams[limit-1].Key})
	}
	for _, t := range teams {
		out.Teams = append(out.Teams, wire.FromTeam(t))
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) getTeam(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "projects:read")
	if !ok {
		return
	}
	id := r.PathValue("teamId")
	if !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "team.not_found")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	team, err := ws.DB.GetTeam(r.Context(), p.Viewer(a.opts.Clock.Now()), id)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "team.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "get team", err)
		return
	}
	writeJSON(w, http.StatusOK, wire.FromTeam(team))
}
