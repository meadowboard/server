package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/auth"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// agentJSON is the Agent schema.
type agentJSON struct {
	Actor    wire.Actor        `json:"actor"`
	Status   string            `json:"status"`
	Details  wire.AgentDetails `json:"details"`
	ClientID *string           `json:"client_id"`
	PausedAt *time.Time        `json:"paused_at"`
}

func fromAgentListing(a store.AgentListing) agentJSON {
	actor, details := wire.FromAgent(a.AgentRecord)
	return agentJSON{Actor: actor, Status: a.Status, Details: details, ClientID: a.ClientID, PausedAt: a.PausedAt}
}

type agentListJSON struct {
	Agents     []agentJSON `json:"agents"`
	NextCursor *string     `json:"next_cursor"`
}

type agentCursor struct {
	CreatedAt time.Time `json:"c"`
	ID        string    `json:"i"`
}

// listAgents is GET /v1/agents: the workspace's agents, oldest first.
func (a *API) listAgents(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireScope(w, r, "members:read"); !ok {
		return
	}
	status := r.URL.Query().Get("status")
	var after agentCursor
	limit, hasCursor, err := paging(r, &after)
	if err == nil && hasCursor && !isUUID(after.ID) {
		err = errBadCursor
	}
	if status != "" && status != "active" && status != "disabled" {
		err = errBadPaging
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	var cursor *store.AgentCursor
	if hasCursor {
		cursor = &store.AgentCursor{CreatedAt: after.CreatedAt, ID: after.ID}
	}
	ws, _ := WorkspaceFrom(r.Context())
	agents, err := ws.DB.ListAgents(r.Context(), status, cursor, limit+1)
	if err != nil {
		a.internalError(w, r, "list agents", err)
		return
	}
	out := agentListJSON{Agents: []agentJSON{}}
	if len(agents) > limit {
		agents = agents[:limit]
		last := agents[limit-1]
		out.NextCursor = encodeCursor(r, agentCursor{CreatedAt: last.CreatedAt, ID: last.ActorID})
	}
	for _, ag := range agents {
		out.Agents = append(out.Agents, fromAgentListing(ag))
	}
	writeJSON(w, http.StatusOK, out)
}

// getAgent is GET /v1/agents/{agentId}.
func (a *API) getAgent(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireScope(w, r, "members:read"); !ok {
		return
	}
	id := r.PathValue("agentId")
	if !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "agent.not_found")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	ag, err := ws.DB.GetAgentListing(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "agent.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "get agent", err)
		return
	}
	writeJSON(w, http.StatusOK, fromAgentListing(ag))
}

type clientCredentialsJSON struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

// createAgentClientSecret is POST /v1/agents/{agentId}/client-secret. Only
// a human with a session may call it: the agent's owner or an admin.
func (a *API) createAgentClientSecret(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	if p.Actor.Kind != "human" || !p.AllScopes {
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "permission.denied")
		return
	}
	var body struct {
		RevokeTokens bool `json:"revoke_tokens"`
	}
	if !a.decodeJSONBody(w, r, &body, true) {
		return
	}
	id := r.PathValue("agentId")
	if !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "agent.not_found")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	creds, err := auth.RotateAgentClient(r.Context(), ws.DB, a.opts.Clock, a.opts.IDs, auth.Manager{ActorID: p.Actor.ID, Role: p.Role}, id, body.RevokeTokens)
	switch {
	case errors.Is(err, auth.ErrAgentNotFound):
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "agent.not_found")
	case errors.Is(err, auth.ErrNotAllowed):
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "agent.not_allowed")
	case errors.Is(err, auth.ErrBuiltinAgent):
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "agent.builtin")
	case err != nil:
		a.internalError(w, r, "create agent client secret", err)
	default:
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusCreated, clientCredentialsJSON{ClientID: creds.ClientID, ClientSecret: creds.Secret})
	}
}
