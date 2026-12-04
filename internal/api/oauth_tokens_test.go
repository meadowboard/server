package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type tokenJSON struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
	RefreshToken string `json:"refresh_token"`
	Error        string `json:"error"`
}

func (e *oauthEnv) form(path string, form url.Values) (int, tokenJSON) {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	var out tokenJSON
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// approvedCode runs an authorization request and approves it as the
// person with the cookie, for a new agent the first time and for agentID
// after.
func (e *oauthEnv) approvedCode(t *testing.T, cookie, agentID string) string {
	t.Helper()
	body := `{"scopes":["items:read","items:write"],"new_agent":{"display_name":"Desk assistant"}}`
	if agentID != "" {
		body = `{"scopes":["items:read","items:write"],"agent_id":"` + agentID + `"}`
	}
	return redirectParams(t, e.decide(cookie, e.requestID(t), "approve", body)).Get("code")
}

func (e *oauthEnv) exchange(code string, change map[string]string) (int, tokenJSON) {
	f := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {e.clientID},
		"redirect_uri": {"http://127.0.0.1:53121/callback"}, "code_verifier": {e.verifier}, "resource": {"https://example.com/mcp"}}
	for k, v := range change {
		f.Set(k, v)
	}
	return e.form("/oauth/token", f)
}

func (e *oauthEnv) refresh(token string) (int, tokenJSON) {
	return e.form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}, "client_id": {e.clientID}})
}

func (e *oauthEnv) works(t *testing.T, token string) bool {
	t.Helper()
	rec := e.get("/v1/me", "Bearer "+token)
	return rec.Code == http.StatusOK
}

func TestOAuthTokens_CodeExchangeAndReuse(t *testing.T) {
	env := newOAuthEnv(t)
	ada := env.signIn(t, "ada@example.org")
	code := env.approvedCode(t, ada, "")

	// Anything that doesn't match the request is rejected, and the code
	// stays usable.
	for name, change := range map[string]map[string]string{
		"verifier":     {"code_verifier": strings.Repeat("w", 50)},
		"redirect URI": {"redirect_uri": "http://127.0.0.1:1/callback"},
		"resource":     {"resource": "https://example.com/v1"},
		"client":       {"client_id": "0193a5e0-0000-7000-8000-00000000ffff"},
		"code":         {"code": "mbc_nope"},
	} {
		if status, out := env.exchange(code, change); status != http.StatusBadRequest || out.Error != "invalid_grant" {
			t.Errorf("wrong %s = %d %+v", name, status, out)
		}
	}
	if status, out := env.exchange(code, map[string]string{"redirect_uri": ""}); status != http.StatusBadRequest || out.Error != "invalid_request" {
		t.Errorf("no redirect URI = %d %+v", status, out)
	}

	status, tok := env.exchange(code, nil)
	if status != http.StatusOK || !strings.HasPrefix(tok.AccessToken, "mbt_") || !strings.HasPrefix(tok.RefreshToken, "mbr_") ||
		tok.TokenType != "Bearer" || tok.ExpiresIn != 3600 || tok.Scope != "items:read items:write" {
		t.Fatalf("exchange = %d %+v", status, tok)
	}
	// The token acts as the agent on Ada's behalf.
	rec := env.get("/v1/me", "Bearer "+tok.AccessToken)
	var me meJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil || rec.Code != http.StatusOK || me.Actor.Kind != "agent" ||
		me.OnBehalfOf == nil || me.OnBehalfOf.ID != testHumanID {
		t.Fatalf("me = %d %s", rec.Code, rec.Body)
	}
	issued := env.lastEvent(t, "token.issued")
	if issued.ActorID != me.Actor.ID || issued.OnBehalfOfID != testHumanID {
		t.Fatalf("token.issued = %+v", issued)
	}

	// Using the code again revokes what it issued.
	if status, out := env.exchange(code, nil); status != http.StatusBadRequest || out.Error != "invalid_grant" {
		t.Fatalf("reuse = %d %+v", status, out)
	}
	if env.works(t, tok.AccessToken) {
		t.Fatal("the access token still works after the code was reused")
	}
	if status, out := env.refresh(tok.RefreshToken); status != http.StatusBadRequest || out.Error != "invalid_grant" {
		t.Fatalf("refresh after reuse = %d %+v", status, out)
	}
	if revoked := env.lastEvent(t, "token.revoked"); revoked.Subject.ID != me.Actor.ID || revoked.ActorID != me.Actor.ID {
		t.Fatalf("token.revoked = %+v", revoked)
	}

	// Codes expire after 60 seconds.
	code = env.approvedCode(t, ada, me.Actor.ID)
	env.clock.Advance(61 * time.Second)
	if status, out := env.exchange(code, nil); status != http.StatusBadRequest || out.Error != "invalid_grant" {
		t.Fatalf("expired code = %d %+v", status, out)
	}
}

func TestOAuthTokens_RefreshRotationAndRevocation(t *testing.T) {
	env := newOAuthEnv(t)
	ada := env.signIn(t, "ada@example.org")
	_, first := env.exchange(env.approvedCode(t, ada, ""), nil)

	// Refreshing replaces the refresh token.
	status, second := env.refresh(first.RefreshToken)
	if status != http.StatusOK || second.RefreshToken == first.RefreshToken || !env.works(t, second.AccessToken) {
		t.Fatalf("refresh = %d %+v", status, second)
	}
	// Presenting the old one revokes the whole grant.
	if status, out := env.refresh(first.RefreshToken); status != http.StatusBadRequest || out.Error != "invalid_grant" {
		t.Fatalf("old refresh token = %d %+v", status, out)
	}
	if env.works(t, second.AccessToken) || env.works(t, first.AccessToken) {
		t.Fatal("tokens still work after a refresh token was reused")
	}
	if status, _ := env.refresh(second.RefreshToken); status != http.StatusBadRequest {
		t.Fatalf("the newest refresh token after reuse = %d", status)
	}

	// Connections list the person's grants and revoke them.
	_, tok := env.exchange(env.approvedCode(t, ada, ""), nil)
	rec := env.do(http.MethodGet, "/v1/me/connections", "", ada, "")
	var list struct {
		Connections []oauthGrantJSON `json:"connections"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK || len(list.Connections) != 1 ||
		list.Connections[0].Client.Name != "Desk assistant" || list.Connections[0].LastUsedAt == nil {
		t.Fatalf("connections = %d %s", rec.Code, rec.Body)
	}
	assertProblem(t, env.get("/v1/me/connections", "Bearer "+tok.AccessToken), http.StatusUnauthorized, "problem.unauthorized")
	grace := env.signIn(t, "grace@example.org")
	assertProblem(t, env.do(http.MethodDelete, "/v1/me/connections/"+list.Connections[0].ID, "", grace, "https://example.com"), http.StatusNotFound, "oauth.connection_not_found")
	if rec := env.do(http.MethodDelete, "/v1/me/connections/"+list.Connections[0].ID, "", ada, "https://example.com"); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	if env.works(t, tok.AccessToken) {
		t.Fatal("the token works after its connection was revoked")
	}
	if revoked := env.lastEvent(t, "token.revoked"); revoked.ActorID != testHumanID {
		t.Fatalf("token.revoked = %+v", revoked)
	}
	assertProblem(t, env.do(http.MethodDelete, "/v1/me/connections/"+list.Connections[0].ID, "", ada, "https://example.com"), http.StatusNotFound, "oauth.connection_not_found")

	// RFC 7009 revocation: another client's token is left alone, the
	// right client's refresh token ends the grant.
	_, tok = env.exchange(env.approvedCode(t, ada, ""), nil)
	if status, _ := env.form("/oauth/revoke", url.Values{"token": {tok.RefreshToken}, "client_id": {"0193a5e0-0000-7000-8000-00000000ffff"}}); status != http.StatusOK || !env.works(t, tok.AccessToken) {
		t.Fatalf("revoke by another client = %d", status)
	}
	if status, _ := env.form("/oauth/revoke", url.Values{"token": {tok.RefreshToken}, "client_id": {env.clientID}}); status != http.StatusOK || env.works(t, tok.AccessToken) {
		t.Fatalf("revoke = %d", status)
	}
	if status, _ := env.form("/oauth/revoke", url.Values{"token": {"mbt_unknown"}, "client_id": {env.clientID}}); status != http.StatusOK {
		t.Fatalf("revoke an unknown token = %d", status)
	}

	// Someone who left the workspace can't refresh.
	_, tok = env.exchange(env.approvedCode(t, ada, ""), nil)
	delete(env.api.opts.Directory.(fakeDirectory), "role:"+testHumanAccount)
	if status, out := env.refresh(tok.RefreshToken); status != http.StatusBadRequest || out.Error != "invalid_grant" {
		t.Fatalf("refresh after leaving = %d %+v", status, out)
	}
}

func TestOAuthDiscovery(t *testing.T) {
	env := newOAuthEnv(t)
	rec := env.get("/.well-known/oauth-authorization-server", "")
	var meta map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil || rec.Code != http.StatusOK || meta["issuer"] != "https://example.com" ||
		meta["authorization_endpoint"] != "https://example.com/oauth/authorize" || meta["registration_endpoint"] != "https://example.com/oauth/register" {
		t.Fatalf("metadata = %d %s", rec.Code, rec.Body)
	}
	rec = env.get("/.well-known/oauth-protected-resource/mcp", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil || rec.Code != http.StatusOK || meta["resource"] != "https://example.com/mcp" {
		t.Fatalf("resource metadata = %d %s", rec.Code, rec.Body)
	}
	if rec := env.get("/.well-known/oauth-protected-resource/other", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown resource = %d", rec.Code)
	}
}

func TestSignOutEverywhere_EndsSessionsAndRevokesConnections(t *testing.T) {
	env := newOAuthEnv(t)
	ada := env.signIn(t, "ada@example.org")
	other := env.signIn(t, "ada@example.org")
	grace := env.signIn(t, "grace@example.org")
	_, first := env.exchange(env.approvedCode(t, ada, ""), nil)
	_, second := env.exchange(env.approvedCode(t, other, ""), nil)
	_, graces := env.exchange(env.approvedCode(t, grace, ""), nil)

	assertProblem(t, env.do(http.MethodDelete, "/v1/me/sessions", "", "", "https://example.com"), http.StatusUnauthorized, "problem.unauthorized")
	rec := env.do(http.MethodDelete, "/v1/me/sessions", "", ada, "https://example.com")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("sign out everywhere = %d %s", rec.Code, rec.Body)
	}
	if c := rec.Result().Cookies(); len(c) != 1 || c[0].Name != sessionCookie || c[0].MaxAge >= 0 {
		t.Fatalf("cookie = %v", c)
	}
	// Both of Ada's sessions and both of her connections are gone;
	// Grace's are not.
	for _, s := range []string{ada, other} {
		assertProblem(t, env.do(http.MethodGet, "/v1/me/sessions", "", s, ""), http.StatusUnauthorized, "problem.unauthorized")
	}
	if env.works(t, first.AccessToken) || env.works(t, second.AccessToken) {
		t.Fatal("a connection still works after signing out everywhere")
	}
	if status, _ := env.refresh(first.RefreshToken); status != http.StatusBadRequest {
		t.Fatalf("refresh after signing out everywhere = %d", status)
	}
	if rec := env.do(http.MethodGet, "/v1/me/sessions", "", grace, ""); rec.Code != http.StatusOK || !env.works(t, graces.AccessToken) {
		t.Fatalf("someone else's session = %d", rec.Code)
	}
}
