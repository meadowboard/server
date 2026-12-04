package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/auth"
	"github.com/meadowboard/server/internal/store"
)

const (
	oauthAppID       = "0193a5e0-0000-7000-8000-00000000a0a1"
	oauthAppClientID = "0193a5e0-0000-7000-8000-00000000a0c1"
	oauthAppRedirect = "https://files.example.com/app/callback"
)

// installOAuthApp installs an app with the given manifest additions
// directly in the store, granted items:read and comments:write.
func (e *oauthEnv) installOAuthApp(t *testing.T, appID, clientID, key, extra string) {
	t.Helper()
	manifest := `{"manifest_version":1,"id":"` + key + `","name_key":"app.name","publisher":{"name":"Example","url":"https://example.com","contact":"apps@example.com"},
		"version":"1.0.0","license":"MIT","base_url":"https://files.example.com/app/","locales":["en"],"scopes":["items:read","comments:write"]` + extra + `}`
	now := e.clock.Now()
	err := e.db.InTx(t.Context(), func(tx *store.Tx) error {
		if err := tx.InsertActor(t.Context(), store.Actor{ID: appID, Kind: "app", DisplayName: key, Status: "active"}, now); err != nil {
			return err
		}
		if err := tx.SaveAppInstallation(t.Context(), store.AppRecord{ActorID: appID, AppKey: key, Manifest: json.RawMessage(manifest),
			ManifestURL: "https://files.example.com/app/manifest.json", GrantedScopes: []string{"items:read", "comments:write"}}, testHumanID, now); err != nil {
			return err
		}
		return tx.InsertOAuthClient(t.Context(), store.OAuthClient{ID: clientID, Kind: "app", ActorID: appID, SecretHash: auth.HashSecret(testClientSecret)}, now)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (e *oauthEnv) appToken(form url.Values, basic bool) (int, tokenJSON) {
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if basic {
		req.SetBasicAuth(oauthAppClientID, testClientSecret)
	}
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	var out tokenJSON
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestOAuthAuthorize_InstalledApp(t *testing.T) {
	env := newOAuthEnv(t)
	env.installOAuthApp(t, oauthAppID, oauthAppClientID, "com.example.files", `,"redirect_uris":["/app/callback"]`)
	ada := env.signIn(t, "ada@example.org")
	env.clientID = oauthAppClientID

	// Only the manifest's redirect URIs are accepted.
	if rec := env.authorize(map[string]string{"redirect_uri": "http://127.0.0.1:53121/callback"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("unregistered redirect = %d", rec.Code)
	}
	rec := env.authorize(map[string]string{"redirect_uri": oauthAppRedirect, "scope": "items:read items:write"})
	loc, err := url.Parse(rec.Header().Get("Location"))
	if rec.Code != http.StatusFound || err != nil || loc.Path != "/authorize" {
		t.Fatalf("authorize = %d %v", rec.Code, rec.Header())
	}
	id := loc.Query().Get("request")

	// The consent page sees the app.
	rec = env.do(http.MethodGet, "/v1/oauth/requests/"+id, "", ada, "")
	var got oauthRequestJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK || got.Client.Kind != "app" ||
		got.Client.Name != "com.example.files" || got.Client.ClientHost == nil || *got.Client.ClientHost != "files.example.com" ||
		got.Client.AppID != oauthAppID || got.RedirectHost != "files.example.com" {
		t.Fatalf("request = %d %s", rec.Code, rec.Body)
	}

	// The app acts itself, so no agent is picked.
	for _, body := range []string{
		`{"scopes":["items:read"],"agent_id":"` + testAgentID + `"}`,
		`{"scopes":["items:read"],"new_agent":{"display_name":"Files"}}`,
	} {
		assertProblem(t, env.decide(ada, id, "approve", body), http.StatusBadRequest, "problem.bad_request")
	}
	rec = env.decide(ada, id, "approve", `{"scopes":["items:read","items:write"]}`)
	var out redirectJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	back, err := url.Parse(out.RedirectTo)
	if err != nil || back.Host != "files.example.com" || back.Path != "/app/callback" || back.Query().Get("state") != "xyz" {
		t.Fatalf("redirect_to = %q", out.RedirectTo)
	}
	code := back.Query().Get("code")
	exchange := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {oauthAppRedirect},
		"code_verifier": {env.verifier}, "resource": {"https://example.com/mcp"}}

	// An app must authenticate with its secret.
	withID := url.Values{"client_id": {oauthAppClientID}}
	for k, v := range exchange {
		withID[k] = v
	}
	if status, tok := env.appToken(withID, false); status != http.StatusUnauthorized || tok.Error != "invalid_client" {
		t.Fatalf("without secret = %d %+v", status, tok)
	}
	withID.Set("client_secret", "mbcs_wrong")
	if status, tok := env.appToken(withID, false); status != http.StatusUnauthorized || tok.Error != "invalid_client" {
		t.Fatalf("wrong secret = %d %+v", status, tok)
	}

	// The token acts as the app for the person, with the approved scopes
	// the app is granted.
	status, tok := env.appToken(exchange, true)
	if status != http.StatusOK || tok.Scope != "items:read" || tok.RefreshToken == "" {
		t.Fatalf("exchange = %d %+v", status, tok)
	}
	if !env.works(t, tok.AccessToken) {
		t.Fatal("app token rejected")
	}
	grant, err := env.db.GetTokenByHash(t.Context(), auth.HashSecret(tok.AccessToken))
	if err != nil || grant.Actor.ID != oauthAppID || grant.OnBehalfOfID != testHumanID {
		t.Fatalf("token = %+v, %v", grant, err)
	}

	// Refreshing needs the secret too.
	if status, out := env.appToken(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok.RefreshToken}, "client_id": {oauthAppClientID}}, false); status != http.StatusUnauthorized || out.Error != "invalid_client" {
		t.Fatalf("refresh without secret = %d %+v", status, out)
	}
	status, tok = env.appToken(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok.RefreshToken}}, true)
	if status != http.StatusOK || tok.Scope != "items:read" {
		t.Fatalf("refresh = %d %+v", status, tok)
	}

	// Public clients still may not send a secret.
	env.clientID = ""
	if status, out := env.form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok.RefreshToken},
		"client_id": {"0193a5e0-0000-7000-8000-00000000ffff"}, "client_secret": {"x"}}); status != http.StatusUnauthorized || out.Error != "invalid_client" {
		t.Fatalf("public client with secret = %d %+v", status, out)
	}

	// Once the app is uninstalled, its grants stop working.
	err = env.db.InTx(t.Context(), func(tx *store.Tx) error { return tx.UninstallApp(t.Context(), oauthAppID, env.clock.Now()) })
	if err != nil {
		t.Fatal(err)
	}
	if status, out := env.appToken(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok.RefreshToken}}, true); status != http.StatusBadRequest || out.Error != "invalid_grant" {
		t.Fatalf("refresh after uninstall = %d %+v", status, out)
	}
	env.clientID = oauthAppClientID
	if rec := env.authorize(map[string]string{"redirect_uri": oauthAppRedirect}); rec.Code != http.StatusBadRequest {
		t.Fatalf("uninstalled app = %d", rec.Code)
	}
}

func TestOAuthAuthorize_AppWithoutRedirectURIs(t *testing.T) {
	env := newOAuthEnv(t)
	env.installOAuthApp(t, oauthAppID, oauthAppClientID, "com.example.files", "")
	env.clientID = oauthAppClientID
	assertProblem(t, env.authorize(map[string]string{"redirect_uri": oauthAppRedirect}), http.StatusBadRequest, "oauth.client_invalid")
}
