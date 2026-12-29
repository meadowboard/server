package api

import (
	"net/http"
	"time"
)

type erasureHoldJSON struct {
	ProjectID string    `json:"project_id"`
	HeldBy    string    `json:"held_by"`
	HeldAt    time.Time `json:"held_at"`
}

// listErasureHolds is GET /v1/erasure-holds (specs/erasure.md, Holds).
func (a *API) listErasureHolds(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireSessionAdmin(w, r); !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	holds, err := ws.DB.ListErasureHolds(r.Context())
	if err != nil {
		a.internalError(w, r, "list erasure holds", err)
		return
	}
	out := struct {
		Holds []erasureHoldJSON `json:"holds"`
	}{[]erasureHoldJSON{}}
	for _, h := range holds {
		out.Holds = append(out.Holds, erasureHoldJSON{ProjectID: h.ProjectID, HeldBy: h.HeldBy, HeldAt: h.HeldAt.UTC()})
	}
	writeJSON(w, http.StatusOK, out)
}
