package api

import (
	"net/http"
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
}

func (a *API) getMe(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	ws, _ := WorkspaceFrom(r.Context())
	me := meJSON{
		Actor:  ActorJSON{ID: p.Actor.ID, Kind: p.Actor.Kind, DisplayName: p.Actor.DisplayName},
		Scopes: p.Scopes,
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
	writeJSON(w, http.StatusOK, me)
}
