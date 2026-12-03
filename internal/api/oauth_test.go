package api

import (
	"context"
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
	testClientID     = "0193a5e0-0000-7000-8000-00000000c001"
	testClientSecret = "mbcs_test-secret"
)

// withAgentClient makes the test agent owned by the test human, grants it
// scopes and gives it an OAuth client.
func (e *testEnv) withAgentClient(t *testing.T, scopes ...string) {
	t.Helper()
	ctx := context.Background()
	err := e.db.InTx(ctx, func(tx *store.Tx) error {
		if err := tx.InsertAgent(ctx, store.Agent{ActorID: testAgentID, OwnerActorID: testHumanID, AutonomyLevel: "propose", GrantedScopes: scopes}, e.clock.Now()); err != nil {
			return err
		}
		return tx.InsertOAuthClient(ctx, store.OAuthClient{ID: testClientID, ActorID: testAgentID, SecretHash: auth.HashSecret(testClientSecret)}, e.clock.Now())
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (e *testEnv) postToken(form url.Values, basicID, basicSecret string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if basicID != "" {
		req.SetBasicAuth(basicID, basicSecret)
	}
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	return rec
}

func TestToken_ClientCredentialsIssuesATokenForTheOwner(t *testing.T) {
	env := newTestEnv(t)
	env.withAgentClient(t, "items:read", "items:propose")

	rec := env.postToken(url.Values{"grant_type": {"client_credentials"}, "scope": {"items:read"}}, testClientID, testClientSecret)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	var tok tokenResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &tok); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tok.AccessToken, auth.TokenPrefix) || tok.TokenType != "Bearer" || tok.ExpiresIn != 3600 || tok.Scope != "items:read" {
		t.Fatalf("token = %+v", tok)
	}

	me := env.get("/v1/me", "Bearer "+tok.AccessToken)
	var got meJSON
	if err := json.Unmarshal(me.Body.Bytes(), &got); err != nil || me.Code != http.StatusOK {
		t.Fatalf("/me = %d %s", me.Code, me.Body)
	}
	if got.Actor.ID != testAgentID || got.OnBehalfOf == nil || got.OnBehalfOf.ID != testHumanID || len(got.Scopes) != 1 {
		t.Fatalf("/me = %+v", got)
	}
}

func TestToken_WithoutScopeGrantsAllGrantedScopes(t *testing.T) {
	env := newTestEnv(t)
	env.withAgentClient(t, "items:read", "items:propose")

	rec := env.postToken(url.Values{"grant_type": {"client_credentials"}, "client_id": {testClientID}, "client_secret": {testClientSecret}}, "", "")
	var tok tokenResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &tok)
	if rec.Code != http.StatusOK || tok.Scope != "items:propose items:read" {
		t.Fatalf("status = %d, token = %+v", rec.Code, tok)
	}
}

func TestToken_Errors(t *testing.T) {
	grant := func(kv ...string) url.Values {
		v := url.Values{"grant_type": {"client_credentials"}}
		for i := 0; i+1 < len(kv); i += 2 {
			v.Add(kv[i], kv[i+1])
		}
		return v
	}
	tests := []struct {
		name        string
		form        url.Values
		id, secret  string
		disable     string // actor to disable first
		removeOwner bool   // remove the owner from the workspace first
		contentType string
		status      int
		code        string
	}{
		{name: "wrong secret", form: grant(), id: testClientID, secret: "mbcs_wrong", status: 401, code: "invalid_client"},
		{name: "unknown client", form: grant(), id: "0193a5e0-0000-7000-8000-00000000c009", secret: testClientSecret, status: 401, code: "invalid_client"},
		{name: "client id not a uuid", form: grant(), id: "agent", secret: testClientSecret, status: 401, code: "invalid_client"},
		{name: "no credentials", form: grant(), status: 401, code: "invalid_client"},
		{name: "disabled agent", form: grant(), id: testClientID, secret: testClientSecret, disable: testAgentID, status: 401, code: "invalid_client"},
		{name: "disabled owner", form: grant(), id: testClientID, secret: testClientSecret, disable: testHumanID, status: 401, code: "invalid_client"},
		{name: "owner no longer a member", form: grant(), id: testClientID, secret: testClientSecret, removeOwner: true, status: 401, code: "invalid_client"},
		{name: "scope not granted", form: grant("scope", "items:write"), id: testClientID, secret: testClientSecret, status: 400, code: "invalid_scope"},
		{name: "other grant", form: url.Values{"grant_type": {"password"}}, id: testClientID, secret: testClientSecret, status: 400, code: "unsupported_grant_type"},
		{name: "no grant", form: url.Values{}, id: testClientID, secret: testClientSecret, status: 400, code: "invalid_request"},
		{name: "basic and form credentials", form: grant("client_id", testClientID), id: testClientID, secret: testClientSecret, status: 400, code: "invalid_request"},
		{name: "repeated parameter", form: grant("scope", "items:read", "scope", "items:read"), id: testClientID, secret: testClientSecret, status: 400, code: "invalid_request"},
		{name: "json body", form: grant(), id: testClientID, secret: testClientSecret, contentType: "application/json", status: 400, code: "invalid_request"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newTestEnv(t)
			env.withAgentClient(t, "items:read")
			if tt.disable != "" {
				if err := env.db.InTx(context.Background(), func(tx *store.Tx) error {
					return tx.SetActorStatus(context.Background(), tt.disable, "disabled", env.clock.Now())
				}); err != nil {
					t.Fatal(err)
				}
			}
			if tt.removeOwner {
				delete(env.api.opts.Directory.(fakeDirectory), "role:"+testHumanAccount)
			}
			req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(tt.form.Encode()))
			ct := tt.contentType
			if ct == "" {
				ct = "application/x-www-form-urlencoded"
			}
			req.Header.Set("Content-Type", ct)
			if tt.id != "" {
				req.SetBasicAuth(tt.id, tt.secret)
			}
			rec := httptest.NewRecorder()
			env.api.ServeHTTP(rec, req)
			var got oauthError
			_ = json.Unmarshal(rec.Body.Bytes(), &got)
			if rec.Code != tt.status || got.Error != tt.code {
				t.Fatalf("got %d %s, want %d %s", rec.Code, rec.Body, tt.status, tt.code)
			}
			if strings.Contains(rec.Body.String(), "access_token") {
				t.Fatal("error response contains a token")
			}
		})
	}
}
