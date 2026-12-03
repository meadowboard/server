package api

import (
	"errors"
	"net/http"
	"slices"

	"github.com/meadowboard/server/internal/auth"
	"github.com/meadowboard/server/internal/store"
)

// ActorJSON is the Actor schema in specs/openapi/v1.yaml.
type ActorJSON struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	DisplayName string `json:"display_name"`
}

type meJSON struct {
	Actor      ActorJSON  `json:"actor"`
	OnBehalfOf *ActorJSON `json:"on_behalf_of,omitempty"`
	Scopes     []string   `json:"scopes"`
	Role       string     `json:"role"`
	// AutonomyLevel is set when the actor is an agent.
	AutonomyLevel *string `json:"autonomy_level,omitempty"`
}

func (a *API) getMe(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	ws, _ := WorkspaceFrom(r.Context())
	me := meJSON{
		Actor:  ActorJSON{ID: p.Actor.ID, Kind: p.Actor.Kind, DisplayName: p.Actor.DisplayName},
		Scopes: p.Scopes,
		Role:   p.Role,
	}
	if p.AllScopes {
		me.Scopes = slices.Clone(auth.Scopes)
	}
	if me.Scopes == nil {
		me.Scopes = []string{}
	}
	if p.OnBehalfOfID != p.Actor.ID {
		other, err := ws.DB.GetActor(r.Context(), p.OnBehalfOfID)
		if err != nil {
			a.opts.Log.ErrorContext(r.Context(), "get on_behalf_of actor", "err", err)
			writeProblem(w, r, a.opts.Messages, http.StatusInternalServerError, "problem.internal")
			return
		}
		me.OnBehalfOf = &ActorJSON{ID: other.ID, Kind: other.Kind, DisplayName: other.DisplayName}
	}
	if p.Actor.Kind == "agent" {
		ag, err := ws.DB.GetAgent(r.Context(), p.Actor.ID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			a.internalError(w, r, "get agent", err)
			return
		}
		if err == nil {
			me.AutonomyLevel = &ag.AutonomyLevel
		}
	}
	writeJSON(w, http.StatusOK, me)
}
