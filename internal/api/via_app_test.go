package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// viaApp submits a mutation as the test human's session, as the web
// client does for an app's bridge request.
func (e *appsEnv) viaApp(t *testing.T, sessionID, appID, name string, args map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	actor, err := e.db.GetActor(t.Context(), testHumanID)
	if err != nil {
		t.Fatal(err)
	}
	e.n++
	body := map[string]any{"client_mutation_id": mutationID(e.n), "name": name, "version": 1, "args": args}
	if appID != "" {
		body["via_app"] = appID
	}
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/v1/mutations", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	ctx := context.WithValue(req.Context(), workspaceKey{}, Workspace{ID: testWorkspaceID, DB: e.db})
	ctx = context.WithValue(ctx, principalKey{}, Principal{Actor: actor, OnBehalfOfID: testHumanID, Role: "member", AllScopes: true, SessionID: sessionID})
	rec := httptest.NewRecorder()
	e.api.submitMutation(rec, req.WithContext(ctx))
	return rec
}

func TestMutations_ViaAnApp(t *testing.T) {
	env := newAppsEnv(t)
	files := env.install(t, filesManifestURL, "items:read", "comments:write")
	comment := func(n int) map[string]any {
		return map[string]any{"comment_id": mutationID(9000 + n), "item_id": item1, "body_md": "From the app"}
	}

	// The app is the actor, the person it acts for is on_behalf_of.
	if res := decodeResult(t, env.viaApp(t, "s1", files.AppID, "addComment", comment(1))); res.Status != "applied" {
		t.Fatalf("via app = %+v", res)
	}
	created := env.lastEvent(t, "comment.created")
	if created.ActorID != files.AppID || created.OnBehalfOfID != testHumanID {
		t.Fatalf("comment.created by %s for %s", created.ActorID, created.OnBehalfOfID)
	}

	// It needs the app's granted scopes, not only the person's.
	assertProblem(t, env.viaApp(t, "s1", files.AppID, "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"title": "Renamed"}}),
		http.StatusForbidden, "permission.scope_missing")

	// Mutations only people may make stay theirs.
	assertProblem(t, env.viaApp(t, "s1", files.AppID, "watchItem", map[string]any{"item_id": item1}), http.StatusForbidden, "permission.denied")

	// Only a signed-in person's client may name an app, and only an installed one.
	assertProblem(t, env.viaApp(t, "", files.AppID, "addComment", comment(2)), http.StatusForbidden, "permission.denied")
	assertProblem(t, env.viaApp(t, "s1", testAgentID, "addComment", comment(3)), http.StatusForbidden, "permission.denied")
	if rec := env.session(t, "admin", http.MethodDelete, "/v1/apps/"+files.AppID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("uninstall = %d %s", rec.Code, rec.Body)
	}
	assertProblem(t, env.viaApp(t, "s1", files.AppID, "addComment", comment(4)), http.StatusForbidden, "permission.denied")

	// Without via_app the session acts as the person.
	if res := decodeResult(t, env.viaApp(t, "s1", "", "addComment", comment(5))); res.Status != "applied" {
		t.Fatalf("as the person = %+v", res)
	}
	if created := env.lastEvent(t, "comment.created"); created.ActorID != testHumanID {
		t.Fatalf("comment.created by %s", created.ActorID)
	}
}
