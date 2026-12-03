package api

import (
	"net/http"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

func TestListMembers(t *testing.T) {
	env := newProposalsEnv(t)
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "owner"}
	owner := env.issue(t, testHumanID, "", "members:read")
	member := env.issue(t, reviewerID, "", "members:read")

	var list memberListJSON
	if code := env.getJSON(t, "/v1/members", owner, &list); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if len(list.Members) != 2 || list.NextCursor != nil ||
		list.Members[0].Actor.ID != testHumanID || list.Members[0].Role != "owner" || list.Members[0].Email != testHumanAccount+"@example.org" ||
		list.Members[1].Actor.ID != reviewerID || list.Members[1].Role != "member" || !list.Members[1].JoinedAt.Equal(fakeJoinedAt) {
		t.Fatalf("members as owner = %+v", list)
	}

	// Paging, and the role filter.
	if code := env.getJSON(t, "/v1/members?limit=1", owner, &list); code != http.StatusOK || len(list.Members) != 1 || list.NextCursor == nil {
		t.Fatalf("first page = %d %+v", code, list)
	}
	if code := env.getJSON(t, "/v1/members?limit=1&cursor="+*list.NextCursor, owner, &list); code != http.StatusOK || len(list.Members) != 1 || list.Members[0].Actor.ID != reviewerID || list.NextCursor != nil {
		t.Fatalf("second page = %d %+v", code, list)
	}
	if env.getJSON(t, "/v1/members?role=member", owner, &list); len(list.Members) != 1 || list.Members[0].Actor.ID != reviewerID {
		t.Fatalf("role filter = %+v", list)
	}
	if rec := env.get("/v1/members?role=boss", "Bearer "+owner); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown role = %d", rec.Code)
	}

	// Members see no email addresses.
	list = memberListJSON{}
	if code := env.getJSON(t, "/v1/members", member, &list); code != http.StatusOK || len(list.Members) != 2 || list.Members[0].Email != "" || list.Members[1].Email != "" {
		t.Fatalf("members as member = %d %+v", code, list)
	}

	// Guests can't list members, and tokens need members:read.
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "guest"}
	assertProblem(t, env.get("/v1/members", "Bearer "+member), http.StatusForbidden, "permission.denied")
	assertProblem(t, env.get("/v1/members", "Bearer "+env.issue(t, testHumanID, "", "items:read")), http.StatusForbidden, "permission.scope_missing")
}
