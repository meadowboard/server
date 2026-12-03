package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/store"
)

// defaultStatsWindow is how far back agent statistics look by default.
const defaultStatsWindow = 30 * 24 * time.Hour

type agentStatsJSON struct {
	AgentID   string    `json:"agent_id"`
	Since     time.Time `json:"since"`
	Until     time.Time `json:"until"`
	Proposals struct {
		Open       int `json:"open"`
		Approved   int `json:"approved"`
		Rejected   int `json:"rejected"`
		Conflict   int `json:"conflict"`
		Superseded int `json:"superseded"`
	} `json:"proposals"`
	ApprovalRate        *float64 `json:"approval_rate"`
	MutationsApplied    int      `json:"mutations_applied"`
	MedianReviewSeconds *float64 `json:"median_review_seconds"`
}

// getAgentStats is GET /v1/agents/{agentId}/stats.
func (a *API) getAgentStats(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "members:read")
	if !ok {
		return
	}
	id := r.PathValue("agentId")
	if !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "agent.not_found")
		return
	}
	now := a.opts.Clock.Now()
	until, err := timeParam(r, "until", now)
	var since time.Time
	if err == nil {
		since, err = timeParam(r, "since", until.Add(-defaultStatsWindow))
	}
	if err != nil || !since.Before(until) {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	if _, err := ws.DB.GetAgentListing(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "agent.not_found")
		return
	} else if err != nil {
		a.internalError(w, r, "get agent", err)
		return
	}
	s, err := ws.DB.GetAgentStats(r.Context(), p.Viewer(now), id, since, until)
	if err != nil {
		a.internalError(w, r, "agent stats", err)
		return
	}
	out := agentStatsJSON{AgentID: id, Since: since.UTC(), Until: until.UTC(), MutationsApplied: s.MutationsApplied, MedianReviewSeconds: s.MedianReviewSeconds}
	out.Proposals.Open = s.Proposals["open"]
	out.Proposals.Approved = s.Proposals["approved"]
	out.Proposals.Rejected = s.Proposals["rejected"]
	out.Proposals.Conflict = s.Proposals["conflict"]
	out.Proposals.Superseded = s.Proposals["superseded"]
	if reviewed := out.Proposals.Approved + out.Proposals.Rejected; reviewed > 0 {
		rate := float64(out.Proposals.Approved) / float64(reviewed)
		out.ApprovalRate = &rate
	}
	writeJSON(w, http.StatusOK, out)
}

// timeParam parses an RFC 3339 query parameter, or returns def when it is
// absent.
func timeParam(r *http.Request, name string, def time.Time) (time.Time, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, nil
	}
	return time.Parse(time.RFC3339Nano, v)
}
