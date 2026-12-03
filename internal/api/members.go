package api

import (
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// memberJSON is the Member schema.
type memberJSON struct {
	Actor    wire.Actor `json:"actor"`
	Role     string     `json:"role"`
	JoinedAt time.Time  `json:"joined_at"`
	Email    string     `json:"email,omitempty"`
}

type memberListJSON struct {
	Members    []memberJSON `json:"members"`
	NextCursor *string      `json:"next_cursor"`
}

type memberCursor struct {
	JoinedAt  time.Time `json:"j"`
	AccountID string    `json:"a"`
}

var memberRoles = map[string]bool{"owner": true, "admin": true, "member": true, "guest": true}

// listMembers is GET /v1/members: the workspace's human members, oldest
// membership first (specs/members.md). Guests may not list members, and
// only owners and admins see email addresses.
func (a *API) listMembers(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "members:read")
	if !ok {
		return
	}
	if p.Role == "guest" {
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "permission.denied")
		return
	}
	var after memberCursor
	limit, hasCursor, err := paging(r, &after)
	if err == nil && hasCursor && !isUUID(after.AccountID) {
		err = errBadCursor
	}
	role := r.URL.Query().Get("role")
	if role != "" && !memberRoles[role] {
		err = errBadPaging
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	var cursor *store.MemberCursor
	if hasCursor {
		cursor = &store.MemberCursor{JoinedAt: after.JoinedAt, AccountID: after.AccountID}
	}
	ws, _ := WorkspaceFrom(r.Context())
	members, err := a.opts.Directory.ListWorkspaceMembers(r.Context(), ws.ID, role, cursor, limit+1)
	if err != nil {
		a.internalError(w, r, "list members", err)
		return
	}
	out := memberListJSON{Members: []memberJSON{}}
	if len(members) > limit {
		members = members[:limit]
		last := members[limit-1]
		out.NextCursor = encodeCursor(r, memberCursor{JoinedAt: last.JoinedAt, AccountID: last.AccountID})
	}
	accountIDs := make([]string, len(members))
	for i, m := range members {
		accountIDs[i] = m.AccountID
	}
	actors, err := ws.DB.HumanActorsByAccount(r.Context(), accountIDs)
	if err != nil {
		a.internalError(w, r, "list members", err)
		return
	}
	seesEmail := p.Role == "owner" || p.Role == "admin"
	for _, m := range members {
		actor, ok := actors[m.AccountID]
		if !ok {
			continue // a membership whose actor the workspace hasn't created yet
		}
		entry := memberJSON{
			Actor:    wire.Actor{ID: actor.ID, Kind: actor.Kind, DisplayName: actor.DisplayName},
			Role:     m.Role,
			JoinedAt: m.JoinedAt,
		}
		if seesEmail {
			entry.Email = m.Email
		}
		out.Members = append(out.Members, entry)
	}
	writeJSON(w, http.StatusOK, out)
}
