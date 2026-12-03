package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/store"
)

const (
	invite1 = "0193a5e0-0000-7000-8000-00000000f901"
	invite2 = "0193a5e0-0000-7000-8000-00000000f902"
	invite3 = "0193a5e0-0000-7000-8000-00000000f903"
)

// pendingInvitations lists the pending invitations as Ada, with a session
// and the given role.
func (e *proposalsEnv) pendingInvitations(t *testing.T, role, query string) (*httptest.ResponseRecorder, []invitationJSON, *string) {
	t.Helper()
	actor, err := e.db.GetActor(t.Context(), testHumanID)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/invitations"+query, nil)
	ctx := context.WithValue(req.Context(), workspaceKey{}, Workspace{DB: e.db})
	ctx = context.WithValue(ctx, principalKey{}, Principal{Actor: actor, OnBehalfOfID: testHumanID, Role: role, AllScopes: true})
	rec := httptest.NewRecorder()
	e.api.listInvitations(rec, req.WithContext(ctx))
	var out struct {
		Invitations []invitationJSON `json:"invitations"`
		NextCursor  *string          `json:"next_cursor"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out.Invitations, out.NextCursor
}

func TestInvitations_InviteListAndRevoke(t *testing.T) {
	env := newProposalsEnv(t)
	env.setRole(testHumanAccount, "admin")

	wantApplied(t, env.asSession(t, testHumanID, "admin", "inviteMember", map[string]any{"invitation_id": invite1, "email": "Lin@Example.com", "role": "member"}))
	ev := env.lastEvent(t, "invitation.created")
	if ev.Visibility != store.VisibilityAdmins || ev.Subject.Kind != "invitation" || ev.Subject.ID != invite1 || !strings.Contains(string(ev.Payload), "Lin@Example.com") {
		t.Fatalf("event = %+v %s", ev, ev.Payload)
	}
	// One pending invitation per address, whatever its case.
	wantRejected(t, env.asSession(t, testHumanID, "admin", "inviteMember", map[string]any{"invitation_id": invite2, "email": "lin@example.COM", "role": "guest"}), "invitation.already_pending")
	// Members can't be invited again.
	wantRejected(t, env.asSession(t, testHumanID, "admin", "inviteMember", map[string]any{"invitation_id": invite2, "email": reviewerAccount + "@example.org", "role": "guest"}), "member.already_member")
	// Only owners invite owners; members and tokens can't invite.
	wantRejected(t, env.asSession(t, testHumanID, "admin", "inviteMember", map[string]any{"invitation_id": invite2, "email": "boss@example.com", "role": "owner"}), "permission.denied")
	wantRejected(t, env.asSession(t, reviewerID, "member", "inviteMember", map[string]any{"invitation_id": invite2, "email": "x@example.com", "role": "guest"}), "permission.denied")
	assertProblem(t, env.send(t, "inviteMember", map[string]any{"invitation_id": invite2, "email": "x@example.com", "role": "guest"}), http.StatusForbidden, "permission.denied")
	wantApplied(t, env.asSession(t, testHumanID, "admin", "inviteMember", map[string]any{"invitation_id": invite2, "email": "kai@example.com", "role": "guest"}))

	rec, list, next := env.pendingInvitations(t, "admin", "?limit=1")
	if rec.Code != http.StatusOK || len(list) != 1 || list[0].ID != invite1 || list[0].Email != "Lin@Example.com" || list[0].InvitedByID != testHumanID ||
		!list[0].ExpiresAt.Equal(env.clock.Now().Add(14*24*time.Hour)) || next == nil {
		t.Fatalf("first page = %d %+v %v", rec.Code, list, next)
	}
	if _, list, next := env.pendingInvitations(t, "admin", "?limit=1&cursor="+*next); len(list) != 1 || list[0].ID != invite2 || next != nil {
		t.Fatalf("second page = %+v %v", list, next)
	}
	if rec, _, _ := env.pendingInvitations(t, "member", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("a member listing = %d", rec.Code)
	}

	// Revoking takes it off the list, once.
	wantApplied(t, env.asSession(t, testHumanID, "admin", "revokeInvitation", map[string]any{"invitation_id": invite1}))
	revoked := env.lastEvent(t, "invitation.revoked")
	if revoked.Subject.ID != invite1 || revoked.Visibility != store.VisibilityAdmins {
		t.Fatalf("event = %+v", revoked)
	}
	wantApplied(t, env.asSession(t, testHumanID, "admin", "revokeInvitation", map[string]any{"invitation_id": invite1}))
	if env.lastEvent(t, "invitation.revoked").Seq != revoked.Seq {
		t.Fatal("revoking twice emitted another event")
	}
	wantRejected(t, env.asSession(t, testHumanID, "admin", "revokeInvitation", map[string]any{"invitation_id": invite3}), "invitation.not_found")
	if _, list, _ := env.pendingInvitations(t, "admin", ""); len(list) != 1 || list[0].ID != invite2 {
		t.Fatalf("after revoking = %+v", list)
	}
	// The address can be invited again.
	wantApplied(t, env.asSession(t, testHumanID, "admin", "inviteMember", map[string]any{"invitation_id": invite3, "email": "lin@example.com", "role": "admin"}))

	// Expired invitations drop off the list and don't block a new one.
	env.clock.Advance(15 * 24 * time.Hour)
	if _, list, _ := env.pendingInvitations(t, "admin", ""); len(list) != 0 {
		t.Fatalf("expired still listed: %+v", list)
	}
	wantApplied(t, env.asSession(t, testHumanID, "admin", "inviteMember", map[string]any{"invitation_id": "0193a5e0-0000-7000-8000-00000000f904", "email": "kai@example.com", "role": "guest"}))
}
