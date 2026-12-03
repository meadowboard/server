package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

type agentResponse struct {
	Actor   struct{ ID, Kind string } `json:"actor"`
	Status  string                    `json:"status"`
	Details struct {
		OwnerActorID  string   `json:"owner_actor_id"`
		AutonomyLevel string   `json:"autonomy_level"`
		GrantedScopes []string `json:"granted_scopes"`
	} `json:"details"`
	ClientID *string `json:"client_id"`
}

// rotateSecret calls the client-secret endpoint as a human with a session.
func (e *testEnv) rotateSecret(t *testing.T, actorID, role, agentID, body string) *httptest.ResponseRecorder {
	t.Helper()
	actor, err := e.db.GetActor(context.Background(), actorID)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/agents/"+agentID+"/client-secret", strings.NewReader(body))
	req.SetPathValue("agentId", agentID)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	ctx := context.WithValue(req.Context(), workspaceKey{}, Workspace{DB: e.db})
	ctx = context.WithValue(ctx, principalKey{}, Principal{Actor: actor, OnBehalfOfID: actorID, Role: role, AllScopes: true})
	rec := httptest.NewRecorder()
	e.api.createAgentClientSecret(rec, req.WithContext(ctx))
	return rec
}

func TestAgents_ListAndGet(t *testing.T) {
	env := newProposalsEnv(t)
	token := env.issue(t, testHumanID, "", "members:read")

	var list struct {
		Agents     []agentResponse `json:"agents"`
		NextCursor *string         `json:"next_cursor"`
	}
	if code := env.getJSON(t, "/v1/agents", token, &list); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if len(list.Agents) != 1 || list.Agents[0].Actor.ID != testAgentID || list.Agents[0].Details.OwnerActorID != testHumanID || list.Agents[0].ClientID == nil {
		t.Fatalf("agents = %+v", list)
	}
	env.getJSON(t, "/v1/agents?status=disabled", token, &list)
	if len(list.Agents) != 0 {
		t.Fatalf("disabled agents = %+v", list)
	}

	var one agentResponse
	if code := env.getJSON(t, "/v1/agents/"+testAgentID, token, &one); code != http.StatusOK || one.Status != "active" || one.Actor.Kind != "agent" {
		t.Fatalf("get = %d %+v", code, one)
	}
	if code := env.getJSON(t, "/v1/agents/"+testHumanID, token, &one); code != http.StatusNotFound {
		t.Fatalf("a human as an agent = %d", code)
	}
	if code := env.getJSON(t, "/v1/agents", env.issue(t, testHumanID, "", "items:read"), &list); code != http.StatusForbidden {
		t.Fatalf("without members:read = %d", code)
	}
}

func TestAgents_ClientSecretRotation(t *testing.T) {
	env := newProposalsEnv(t)
	before, _ := env.db.GetAgentListing(context.Background(), testAgentID)

	// Access tokens can't manage credentials, and only the owner or an admin may.
	req := httptest.NewRequest(http.MethodPost, "/v1/agents/"+testAgentID+"/client-secret", nil)
	req.Header.Set("Authorization", "Bearer "+env.token)
	rec := httptest.NewRecorder()
	env.api.ServeHTTP(rec, req)
	assertProblem(t, rec, http.StatusForbidden, "permission.denied")
	assertProblem(t, env.rotateSecret(t, reviewerID, "member", testAgentID, ""), http.StatusForbidden, "agent.not_allowed")
	assertProblem(t, env.rotateSecret(t, testHumanID, "member", reviewerID, ""), http.StatusNotFound, "agent.not_found")
	assertProblem(t, env.rotateSecret(t, testHumanID, "member", testAgentID, `{"bogus": true}`), http.StatusBadRequest, "problem.bad_request")

	rec = env.rotateSecret(t, testHumanID, "member", testAgentID, "")
	var creds struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &creds) != nil || !strings.HasPrefix(creds.ClientSecret, "mbcs_") {
		t.Fatalf("rotate = %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("credentials response may be cached")
	}
	ev := env.lastEvent(t, "agent.client_secret_created")
	var p struct {
		ClientID        string  `json:"client_id"`
		RevokedClientID *string `json:"revoked_client_id"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	if p.ClientID != creds.ClientID || p.RevokedClientID == nil || *p.RevokedClientID != *before.ClientID || ev.Visibility != store.VisibilityAgentOwner ||
		strings.Contains(string(ev.Payload), creds.ClientSecret) {
		t.Fatalf("event = %+v %s", ev, ev.Payload)
	}

	// The new credentials work and the old ones don't.
	if rec := env.postToken(url.Values{"grant_type": {"client_credentials"}}, creds.ClientID, creds.ClientSecret); rec.Code != http.StatusOK {
		t.Fatalf("new credentials = %d %s", rec.Code, rec.Body)
	}
	if rec := env.postToken(url.Values{"grant_type": {"client_credentials"}}, testClientID, testClientSecret); rec.Code == http.StatusOK {
		t.Fatal("old credentials still work")
	}
	// Tokens stay valid unless revoke_tokens is set.
	if rec := env.get("/v1/me", "Bearer "+env.agent); rec.Code != http.StatusOK {
		t.Fatalf("agent token after rotation = %d", rec.Code)
	}
	if rec := env.rotateSecret(t, testHumanID, "admin", testAgentID, `{"revoke_tokens": true}`); rec.Code != http.StatusCreated {
		t.Fatalf("rotate with revoke = %d", rec.Code)
	}
	if rec := env.get("/v1/me", "Bearer "+env.agent); rec.Code != http.StatusUnauthorized {
		t.Fatalf("agent token after revoke = %d", rec.Code)
	}
}
