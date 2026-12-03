package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/store"
)

func TestValidRedirectURI(t *testing.T) {
	for uri, want := range map[string]bool{
		"https://app.example.com/callback":   true,
		"http://127.0.0.1:8123/cb":           true,
		"http://[::1]/cb":                    true,
		"com.example.app:/oauth":             true,
		"http://app.example.com/cb":          false,
		"http://localhost:8123/cb":           false,
		"https://app.example.com/cb#frag":    false,
		"https://user:pw@app.example.com/cb": false,
		"javascript:alert(1)":                false,
		"myapp:/cb":                          false,
		"/relative":                          false,
		"":                                   false,
	} {
		if got := validRedirectURI(uri); got != want {
			t.Errorf("validRedirectURI(%q) = %v", uri, got)
		}
	}
	for _, c := range []struct {
		registered, given string
		want              bool
	}{
		{"https://app.example.com/cb", "https://app.example.com/cb", true},
		{"https://app.example.com/cb", "https://app.example.com/cb/", false},
		{"https://app.example.com:443/cb", "https://app.example.com:8443/cb", false},
		{"http://127.0.0.1/cb", "http://127.0.0.1:53121/cb", true},
		{"http://127.0.0.1:1000/cb", "http://127.0.0.1:2000/cb", true},
		{"http://127.0.0.1/cb", "http://127.0.0.1:2000/other", false},
		{"http://127.0.0.1/cb", "http://[::1]:2000/cb", false},
	} {
		if got := redirectMatches(c.registered, c.given); got != c.want {
			t.Errorf("redirectMatches(%q, %q) = %v", c.registered, c.given, got)
		}
	}
}

type oauthEnv struct {
	*signInEnv
	clientID string
	verifier string
}

func newOAuthEnv(t *testing.T) *oauthEnv {
	t.Helper()
	env := &oauthEnv{signInEnv: newSignInEnv(t), verifier: strings.Repeat("v", 50)}
	rec := env.post("/oauth/register", `{"client_name":"Desk assistant","redirect_uris":["http://127.0.0.1/callback","https://assistant.example.org/cb"],"logo_uri":"ignored"}`)
	var c registeredClientJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil || rec.Code != http.StatusCreated || c.TokenEndpointAuthMethod != "none" || len(c.RedirectURIs) != 2 {
		t.Fatalf("register = %d %s", rec.Code, rec.Body)
	}
	env.clientID = c.ClientID
	return env
}

func (e *oauthEnv) post(path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	return rec
}

func (e *oauthEnv) challenge() string {
	sum := sha256.Sum256([]byte(e.verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// authorize sends an authorization request with the given parameters
// changed from a valid one ("" removes one).
func (e *oauthEnv) authorize(change map[string]string) *httptest.ResponseRecorder {
	q := url.Values{"response_type": {"code"}, "client_id": {e.clientID}, "redirect_uri": {"http://127.0.0.1:53121/callback"},
		"code_challenge": {e.challenge()}, "code_challenge_method": {"S256"}, "state": {"xyz"},
		"scope": {"items:read items:write"}, "resource": {"https://example.com/mcp"}}
	for k, v := range change {
		if v == "" {
			q.Del(k)
		} else {
			q.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil))
	return rec
}

// requestID follows a successful authorization request to the consent
// page and returns the request id.
func (e *oauthEnv) requestID(t *testing.T) string {
	t.Helper()
	rec := e.authorize(nil)
	loc, err := url.Parse(rec.Header().Get("Location"))
	if rec.Code != http.StatusFound || err != nil || loc.Path != "/authorize" || loc.Query().Get("request") == "" {
		t.Fatalf("authorize = %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	return loc.Query().Get("request")
}

func (e *oauthEnv) decide(cookie, id, action, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1/oauth/requests/"+id+"/"+action, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Cookie", "mb_session="+cookie)
	req.Header.Set("Origin", "https://example.com")
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	return rec
}

func redirectParams(t *testing.T, rec *httptest.ResponseRecorder) url.Values {
	t.Helper()
	var out redirectJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("decision = %d %s", rec.Code, rec.Body)
	}
	u, err := url.Parse(out.RedirectTo)
	if err != nil || u.Host != "127.0.0.1:53121" || u.Path != "/callback" {
		t.Fatalf("redirect_to = %q", out.RedirectTo)
	}
	return u.Query()
}

func TestOAuthAuthorize_ConsentApproveAndDeny(t *testing.T) {
	env := newOAuthEnv(t)
	ada := env.signIn(t, "ada@example.org")
	id := env.requestID(t)

	// The consent page reads the request with a session only.
	rec := env.do(http.MethodGet, "/v1/oauth/requests/"+id, "", ada, "")
	var got oauthRequestJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK || got.Client.Name != "Desk assistant" ||
		got.Client.Kind != "registered" || got.Client.ClientHost != nil || got.RedirectHost != "localhost" ||
		strings.Join(got.Scopes, " ") != "items:read items:write" || got.Resource != "https://example.com/mcp" ||
		!got.ExpiresAt.Equal(env.clock.Now().Add(10*time.Minute)) {
		t.Fatalf("request = %d %s", rec.Code, rec.Body)
	}
	assertProblem(t, env.get("/v1/oauth/requests/"+id, "Bearer "+env.token), http.StatusUnauthorized, "problem.unauthorized")

	// Scopes the client didn't ask for can't be approved.
	assertProblem(t, env.decide(ada, id, "approve", `{"scopes":["projects:write"],"new_agent":{"display_name":"Desk assistant"}}`),
		http.StatusUnprocessableEntity, "oauth.scopes_invalid")
	assertProblem(t, env.decide(ada, id, "approve", `{"scopes":["items:read"]}`), http.StatusBadRequest, "problem.bad_request")

	// Approving with a new agent creates it and sends back a code.
	params := redirectParams(t, env.decide(ada, id, "approve", `{"scopes":["items:read"],"new_agent":{"display_name":"Desk assistant"}}`))
	if !strings.HasPrefix(params.Get("code"), "mbc_") || params.Get("state") != "xyz" || params.Get("iss") != "https://example.com" {
		t.Fatalf("params = %v", params)
	}
	created := env.lastEvent(t, "actor.created")
	agent, err := env.db.GetAgent(t.Context(), created.Subject.ID)
	if err != nil || agent.OwnerActorID != testHumanID || agent.AutonomyLevel != "propose" || strings.Join(agent.GrantedScopes, " ") != "items:read" {
		t.Fatalf("agent = %+v, %v", agent, err)
	}
	stored, err := env.db.GetOAuthRequest(t.Context(), id)
	if err != nil || stored.GrantID == nil || stored.DecidedAt == nil || !stored.CodeExpiresAt.Equal(env.clock.Now().Add(time.Minute)) {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
	// A request is decided once.
	assertProblem(t, env.decide(ada, id, "deny", ""), http.StatusNotFound, "oauth.request_not_found")
	assertProblem(t, env.do(http.MethodGet, "/v1/oauth/requests/"+id, "", ada, ""), http.StatusNotFound, "oauth.request_not_found")

	// Another request, approved for an agent the person already owns.
	id = env.requestID(t)
	grace := env.signIn(t, "grace@example.org")
	assertProblem(t, env.decide(grace, id, "approve", `{"scopes":["items:read"],"agent_id":"`+agent.ActorID+`"}`),
		http.StatusUnprocessableEntity, "oauth.agent_invalid")
	redirectParams(t, env.decide(ada, id, "approve", `{"scopes":["items:read","items:write"],"agent_id":"`+agent.ActorID+`"}`))

	// Denying sends access_denied back.
	id = env.requestID(t)
	params = redirectParams(t, env.decide(ada, id, "deny", ""))
	if params.Get("error") != "access_denied" || params.Get("state") != "xyz" || params.Has("code") {
		t.Fatalf("params = %v", params)
	}

	// Requests expire after 10 minutes.
	id = env.requestID(t)
	env.clock.Advance(10 * time.Minute)
	assertProblem(t, env.decide(ada, id, "deny", ""), http.StatusNotFound, "oauth.request_not_found")
}

func TestOAuthAuthorize_Errors(t *testing.T) {
	env := newOAuthEnv(t)

	// Without a valid client and redirect URI, nothing redirects.
	for name, change := range map[string]map[string]string{
		"unknown client":       {"client_id": "0193a5e0-0000-7000-8000-00000000ffff"},
		"not a client":         {"client_id": "nope"},
		"unregistered address": {"redirect_uri": "https://evil.example/cb"},
		"no redirect URI":      {"redirect_uri": ""},
	} {
		rec := env.authorize(change)
		if rec.Code != http.StatusBadRequest || rec.Header().Get("Location") != "" {
			t.Errorf("%s = %d %v", name, rec.Code, rec.Header())
		}
	}
	// Other errors go back to the client with the state.
	for want, change := range map[string]map[string]string{
		"unsupported_response_type": {"response_type": "token"},
		"invalid_request":           {"code_challenge_method": "plain"},
		"invalid_target":            {"resource": "https://other.example.com/v1"},
		"invalid_scope":             {"scope": "items:read admin"},
	} {
		rec := env.authorize(change)
		loc, err := url.Parse(rec.Header().Get("Location"))
		if rec.Code != http.StatusFound || err != nil || loc.Host != "127.0.0.1:53121" || loc.Query().Get("error") != want || loc.Query().Get("state") != "xyz" {
			t.Errorf("%s = %d %v", want, rec.Code, rec.Header())
		}
	}
	// No scope asks for every scope.
	rec := env.authorize(map[string]string{"scope": "", "code_challenge": ""})
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "error=invalid_request") {
		t.Fatalf("no challenge = %d %s", rec.Code, loc)
	}

	// Registration accepts only public clients with safe redirect URIs.
	for body, want := range map[string]string{
		`{"client_name":"x","redirect_uris":["http://app.example.com/cb"]}`:                                               "invalid_redirect_uri",
		`{"client_name":"x","redirect_uris":[]}`:                                                                          "invalid_redirect_uri",
		`{"client_name":"","redirect_uris":["https://a.example/cb"]}`:                                                     "invalid_client_metadata",
		`{"client_name":"x","redirect_uris":["https://a.example/cb"],"token_endpoint_auth_method":"client_secret_basic"}`: "invalid_client_metadata",
		`{"client_name":"x","redirect_uris":["https://a.example/cb"],"grant_types":["client_credentials"]}`:               "invalid_client_metadata",
	} {
		rec := env.post("/oauth/register", body)
		var e registrationError
		if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil || rec.Code != http.StatusBadRequest || e.Error != want {
			t.Errorf("%s = %d %s", body, rec.Code, rec.Body)
		}
	}
	// Agent clients can't use the authorization endpoint.
	err := env.db.InTx(t.Context(), func(tx *store.Tx) error {
		return tx.InsertOAuthClient(t.Context(), store.OAuthClient{ID: "0193a5e0-0000-7000-8000-00000000fc01", ActorID: testAgentID, SecretHash: []byte("x")}, env.clock.Now())
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := env.authorize(map[string]string{"client_id": "0193a5e0-0000-7000-8000-00000000fc01"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("agent client = %d", rec.Code)
	}
}
