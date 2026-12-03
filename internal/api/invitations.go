package api

import (
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/store"
)

type invitationJSON struct {
	ID          string    `json:"id"`
	Email       string    `json:"email"`
	Role        string    `json:"role"`
	InvitedByID string    `json:"invited_by_actor_id"`
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type invitationCursor struct {
	CreatedAt time.Time `json:"c"`
	ID        string    `json:"i"`
}

// listInvitations is GET /v1/invitations: pending invitations, oldest
// first, for owners and admins with a session (specs/members.md).
func (a *API) listInvitations(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireSessionAdmin(w, r); !ok {
		return
	}
	var after invitationCursor
	limit, hasCursor, err := paging(r, &after)
	if err == nil && hasCursor && !isUUID(after.ID) {
		err = errBadCursor
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	var cursor *store.InvitationCursor
	if hasCursor {
		cursor = &store.InvitationCursor{CreatedAt: after.CreatedAt, ID: after.ID}
	}
	ws, _ := WorkspaceFrom(r.Context())
	list, err := ws.DB.ListPendingInvitations(r.Context(), a.opts.Clock.Now(), cursor, limit+1)
	if err != nil {
		a.internalError(w, r, "list invitations", err)
		return
	}
	out := struct {
		Invitations []invitationJSON `json:"invitations"`
		NextCursor  *string          `json:"next_cursor"`
	}{Invitations: []invitationJSON{}}
	if len(list) > limit {
		list = list[:limit]
		last := list[limit-1]
		out.NextCursor = encodeCursor(r, invitationCursor{CreatedAt: last.CreatedAt, ID: last.ID})
	}
	for _, i := range list {
		out.Invitations = append(out.Invitations, invitationJSON{ID: i.ID, Email: i.Email, Role: i.Role, InvitedByID: i.InvitedByID,
			CreatedAt: i.CreatedAt.UTC(), ExpiresAt: i.ExpiresAt.UTC()})
	}
	writeJSON(w, http.StatusOK, out)
}
