package api

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

const (
	actorsProject = "0193a5e0-0000-7000-8000-00000000f0a3"
	actorsItem    = "0193a5e0-0000-7000-8000-00000000f0a4"
	actorZofieID  = "0193a5e0-0000-7000-8000-00000000a0a1"
	actorOldBotID = "0193a5e0-0000-7000-8000-00000000a0a2"
)

// listActorNames returns the display names of every actor a listActors
// request returns, following cursors limit actors at a time.
func (e *proposalsEnv) listActorNames(t *testing.T, token string, params url.Values, limit int) []string {
	t.Helper()
	var names []string
	params = maps.Clone(params)
	params.Set("limit", strconv.Itoa(limit))
	for range 50 {
		var page actorListJSON
		if code := e.getJSON(t, "/v1/actors?"+params.Encode(), token, &page); code != http.StatusOK {
			t.Fatalf("list actors %v: status = %d", params, code)
		}
		for _, a := range page.Actors {
			names = append(names, a.DisplayName)
		}
		if page.NextCursor == nil {
			return names
		}
		params.Set("cursor", *page.NextCursor)
	}
	t.Fatal("listing did not end")
	return nil
}

func newActorsEnv(t *testing.T) *proposalsEnv {
	t.Helper()
	env := newProposalsEnv(t)
	ctx := context.Background()
	if err := env.db.InTx(ctx, func(tx *store.Tx) error {
		if err := tx.InsertActor(ctx, store.Actor{ID: actorZofieID, Kind: "app", DisplayName: "Žofie Nováková", Status: "active"}, env.clock.Now()); err != nil {
			return err
		}
		return tx.InsertActor(ctx, store.Actor{ID: actorOldBotID, Kind: "agent", DisplayName: "Old bot", Status: "disabled"}, env.clock.Now())
	}); err != nil {
		t.Fatal(err)
	}
	body := createProjectBody(2, actorsProject, "PRV")
	body["args"].(map[string]any)["visibility"] = "private"
	decodeResult(t, env.mutate(t, env.token, body))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": actorsItem, "project_id": actorsProject, "title": "Plan"}))
	return env
}

func TestListActors(t *testing.T) {
	env := newActorsEnv(t)
	member := env.issue(t, testHumanID, "", "members:read")
	decodeResult(t, env.send(t, "addProjectMember", map[string]any{"project_id": actorsProject, "actor_id": reviewerID}))
	tests := []struct {
		name   string
		params url.Values
		want   []string
	}{
		{"active actors by name", url.Values{}, []string{"Ada", "Grace", "Triage bot", "Žofie Nováková"}},
		{"one kind", url.Values{"kind": {"agent"}}, []string{"Triage bot"}},
		{"word prefix, any case", url.Values{"q": {"BOT"}}, []string{"Triage bot"}},
		{"not inside a word", url.Values{"q": {"race"}}, nil},
		{"accents are ignored", url.Values{"q": {"novak"}}, []string{"Žofie Nováková"}},
		{"punctuation only", url.Values{"q": {"!!"}}, nil},
		{"disabled ones on request", url.Values{"include_disabled": {"true"}, "kind": {"agent"}}, []string{"Old bot", "Triage bot"}},
		{"by id, disabled included", url.Values{"id": {actorOldBotID + "," + reviewerID + ",0193a5e0-0000-7000-8000-00000000a0ff"}}, []string{"Grace", "Old bot"}},
		{"project members", url.Values{"project": {actorsProject}}, []string{"Ada", "Grace"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, limit := range []int{1, 2, 10} {
				if got := env.listActorNames(t, member, tt.params, limit); !slices.Equal(got, tt.want) {
					t.Fatalf("limit %d: got %q, want %q", limit, got, tt.want)
				}
			}
		})
	}

	for name, params := range map[string]string{
		"unknown kind": "kind=robot",
		"bad id":       "id=nope",
		"bad project":  "project=nope",
		"empty query":  "q=",
		"bad flag":     "include_disabled=yes",
		"bad cursor":   "cursor=bm9wZQ",
	} {
		if rec := env.get("/v1/actors?"+params, "Bearer "+member); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d", name, rec.Code)
		}
	}
	assertProblem(t, env.get("/v1/actors?project=0193a5e0-0000-7000-8000-00000000f0ff", "Bearer "+member), http.StatusNotFound, "project.not_found")
}

func TestListActors_Scopes(t *testing.T) {
	env := newActorsEnv(t)
	items := env.issue(t, testHumanID, "", "items:read")
	assertProblem(t, env.get("/v1/actors", "Bearer "+items), http.StatusForbidden, "permission.scope_missing")
	// A sync client resolves the actors its records name with items:read.
	if got := env.listActorNames(t, items, url.Values{"id": {reviewerID}}, 10); !slices.Equal(got, []string{"Grace"}) {
		t.Fatalf("by id with items:read = %q", got)
	}
}

func TestListActors_Guest(t *testing.T) {
	env := newActorsEnv(t)
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "guest"}
	guest := env.issue(t, reviewerID, "", "members:read", "items:read")

	// A guest who sees no project sees only itself.
	if got := env.listActorNames(t, guest, url.Values{}, 10); !slices.Equal(got, []string{"Grace"}) {
		t.Fatalf("guest without projects = %q", got)
	}
	if got := env.listActorNames(t, guest, url.Values{"id": {testHumanID, testAgentID}}, 10); got != nil {
		t.Fatalf("guest by id = %q", got)
	}
	assertProblem(t, env.get("/v1/actors?project="+actorsProject, "Bearer "+guest), http.StatusNotFound, "project.not_found")

	// As a member of the project, it sees the project's members and the
	// actors of what it can see, but not the rest of the workspace.
	decodeResult(t, env.send(t, "addProjectMember", map[string]any{"project_id": actorsProject, "actor_id": reviewerID}))
	if got := env.listActorNames(t, guest, url.Values{}, 10); !slices.Equal(got, []string{"Ada", "Grace"}) {
		t.Fatalf("guest in the project = %q", got)
	}

	// An agent added to the project, then assigned an item there, becomes
	// visible too.
	decodeResult(t, env.send(t, "addProjectMember", map[string]any{"project_id": actorsProject, "actor_id": testAgentID}))
	decodeResult(t, env.send(t, "assign", map[string]any{"item_id": actorsItem, "assignee_actor_id": testAgentID}))
	if got := env.listActorNames(t, guest, url.Values{}, 10); !slices.Equal(got, []string{"Ada", "Grace", "Triage bot"}) {
		t.Fatalf("guest after the agent was assigned = %q", got)
	}
}

func TestListActors_ItemAccess(t *testing.T) {
	env := newActorsEnv(t)
	decodeResult(t, env.send(t, "grantItemAccess", map[string]any{"item_id": actorsItem, "actor_id": reviewerID}))
	decodeResult(t, env.send(t, "grantItemAccess", map[string]any{"item_id": actorsItem, "actor_id": testAgentID}))
	reader := env.issue(t, testHumanID, "", "members:read", "confidential:read")
	for _, limit := range []int{1, 10} {
		if got := env.listActorNames(t, reader, url.Values{"item": {actorsItem}}, limit); !slices.Equal(got, []string{"Grace", "Triage bot"}) {
			t.Fatalf("limit %d: item access = %q", limit, got)
		}
	}

	// Revoked access is no longer listed.
	decodeResult(t, env.send(t, "revokeItemAccess", map[string]any{"item_id": actorsItem, "actor_id": testAgentID}))
	if got := env.listActorNames(t, reader, url.Values{"item": {actorsItem}}, 10); !slices.Equal(got, []string{"Grace"}) {
		t.Fatalf("after revoking = %q", got)
	}

	// Who has access is confidential: it needs confidential:read.
	member := env.issue(t, testHumanID, "", "members:read")
	assertProblem(t, env.get("/v1/actors?item="+actorsItem, "Bearer "+member), http.StatusForbidden, "permission.scope_missing")
	assertProblem(t, env.get("/v1/actors?item=0193a5e0-0000-7000-8000-00000000f0ff", "Bearer "+reader), http.StatusNotFound, "item.not_found")
	if rec := env.get("/v1/actors?item=nope", "Bearer "+reader); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad item: status = %d", rec.Code)
	}
}

func TestListActors_ItemAccessHiddenItem(t *testing.T) {
	env := newActorsEnv(t)
	decodeResult(t, env.send(t, "grantItemAccess", map[string]any{"item_id": actorsItem, "actor_id": testAgentID}))
	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": actorsItem, "confidential": true, "embargo_until": nil}))
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "guest"}
	decodeResult(t, env.send(t, "addProjectMember", map[string]any{"project_id": actorsProject, "actor_id": reviewerID}))
	// A guest in the project with confidential:read but no access to the
	// confidential item can't tell it exists, nor who may see it.
	guest := env.issue(t, reviewerID, "", "members:read", "confidential:read")
	assertProblem(t, env.get("/v1/actors?item="+actorsItem, "Bearer "+guest), http.StatusNotFound, "item.not_found")
}
