package api

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/meadowboard/server/internal/store"
)

// The fake's OIDC credentials, kept apart from its other data.
var fakeOIDC = map[*fakeAccounts][]store.OIDCCredential{}

func (f *fakeAccounts) GetAccountByOIDCSubject(ctx context.Context, providerID, subject string) (store.Account, string, error) {
	for _, c := range fakeOIDC[f] {
		if c.ProviderID == providerID && c.Subject == subject {
			acc, err := f.GetAccount(ctx, c.AccountID)
			return acc, c.ID, err
		}
	}
	return store.Account{}, "", store.ErrNotFound
}

func (f *fakeAccounts) AddOIDCCredential(_ context.Context, c store.OIDCCredential, _, _, _ string) error {
	for _, old := range fakeOIDC[f] {
		if old.ProviderID == c.ProviderID && old.Subject == c.Subject {
			return store.ErrDuplicate
		}
	}
	fakeOIDC[f] = append(fakeOIDC[f], c)
	return nil
}

func (f *fakeAccounts) UseOIDCCredential(context.Context, string, time.Time) error { return nil }

const testOIDCProvider = "0193a5e0-0000-7000-8000-0000000e0001"

// fakeIdP is an OIDC provider: discovery, JWKS and a token endpoint that
// checks the PKCE verifier and returns a signed ID token.
type fakeIdP struct {
	srv    *httptest.Server
	key    *rsa.PrivateKey
	now    func() time.Time
	grants map[string]idpGrant // by code
}

type idpGrant struct {
	challenge string
	claims    map[string]any
}

func newFakeIdP(t *testing.T, now func() time.Time) *fakeIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	idp := &fakeIdP{key: key, now: now, grants: map[string]idpGrant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		u := idp.srv.URL
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": u, "authorization_endpoint": u + "/authorize", "token_endpoint": u + "/token",
			"jwks_uri": u + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		g, ok := idp.grants[r.FormValue("code")]
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		user, pass, basic := r.BasicAuth()
		if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge || !basic || user != "meadowboard" || pass != "s3cret" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		delete(idp.grants, r.FormValue("code"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 60, "id_token": idp.sign(t, g.claims)})
	})
	idp.srv = httptest.NewTLSServer(mux)
	t.Cleanup(idp.srv.Close)
	return idp
}

func (idp *fakeIdP) sign(t *testing.T, claims map[string]any) string {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: idp.key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(claims)
	obj, err := signer.Sign(raw)
	if err != nil {
		t.Fatal(err)
	}
	s, err := obj.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type oidcEnv struct {
	*signInEnv
	idp *fakeIdP
}

func newOIDCEnv(t *testing.T) *oidcEnv {
	t.Helper()
	env := newSignInEnv(t)
	idp := newFakeIdP(t, env.clock.Now)
	env.api.opts.OIDCProviders = []OIDCProvider{{ID: testOIDCProvider, Name: "Company SSO", Issuer: idp.srv.URL, ClientID: "meadowboard", ClientSecret: "s3cret"}}
	env.api.opts.OIDCClient = idp.srv.Client()
	return &oidcEnv{signInEnv: env, idp: idp}
}

func (e *oidcEnv) get(path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	return rec
}

// signInFlow is a sign-in in progress at the provider.
type signInFlow struct {
	state, nonce, challenge string
	browser                 *http.Cookie
	authorize               *url.URL
}

func (e *oidcEnv) start(t *testing.T, query string, cookies ...*http.Cookie) signInFlow {
	t.Helper()
	rec := e.get("/v1/auth/oidc/"+testOIDCProvider+"/start"+query, cookies...)
	if rec.Code != http.StatusFound {
		t.Fatalf("start = %d %s", rec.Code, rec.Body)
	}
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	f := signInFlow{state: u.Query().Get("state"), nonce: u.Query().Get("nonce"), challenge: u.Query().Get("code_challenge"), authorize: u}
	for _, c := range rec.Result().Cookies() {
		if c.Name == "mb_oidc" {
			f.browser = c
		}
	}
	if f.browser == nil || !f.browser.HttpOnly || !f.browser.Secure || f.browser.Path != "/v1/auth/oidc/callback" {
		t.Fatalf("browser cookie = %+v", rec.Result().Cookies())
	}
	return f
}

// finish signs in at the provider as the person the claims describe and
// follows the redirect back.
func (e *oidcEnv) finish(t *testing.T, f signInFlow, claims map[string]any, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	now := e.clock.Now()
	full := map[string]any{"iss": e.idp.srv.URL, "aud": "meadowboard", "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "nonce": f.nonce}
	for k, v := range claims {
		full[k] = v
	}
	code := randomToken()
	e.idp.grants[code] = idpGrant{challenge: f.challenge, claims: full}
	return e.get("/v1/auth/oidc/callback?code="+code+"&state="+url.QueryEscape(f.state), append(cookies, f.browser)...)
}

func wantRedirect(t *testing.T, rec *httptest.ResponseRecorder, location string) {
	t.Helper()
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != location {
		t.Fatalf("redirect = %d %q, want %q (%s)", rec.Code, rec.Header().Get("Location"), location, rec.Body)
	}
}

func sessionCookieFrom(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == "mb_session" && strings.HasPrefix(c.Value, "mbs_") {
			return c
		}
	}
	return nil
}

func TestOIDC_ListAndStart(t *testing.T) {
	env := newOIDCEnv(t)
	rec := env.get("/v1/auth/oidc/providers")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"providers":[{"id":"`+testOIDCProvider+`","name":"Company SSO"}]}`+"\n" {
		t.Fatalf("providers = %d %s", rec.Code, rec.Body)
	}

	f := env.start(t, "?return_to=/projects/x%3Fa%3D1")
	q := f.authorize.Query()
	if f.authorize.Host != strings.TrimPrefix(env.idp.srv.URL, "https://") || f.authorize.Path != "/authorize" || q.Get("client_id") != "meadowboard" ||
		q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("scope") != "openid email profile" ||
		q.Get("redirect_uri") != "https://example.com/v1/auth/oidc/callback" || f.nonce == "" || f.challenge == "" {
		t.Fatalf("authorize URL = %s", f.authorize)
	}
	assertProblem(t, env.get("/v1/auth/oidc/0193a5e0-0000-7000-8000-0000000e0999/start"), http.StatusNotFound, "problem.not_found")
	assertProblem(t, env.get("/v1/auth/oidc/"+testOIDCProvider+"/start?link=true"), http.StatusUnauthorized, "problem.unauthorized")

	// A provider that can't be reached fails back to the sign-in page.
	env.api.opts.OIDCProviders[0].Issuer = "https://127.0.0.1:1"
	env.api.oidc.providers = nil
	wantRedirect(t, env.get("/v1/auth/oidc/"+testOIDCProvider+"/start"), "/sign-in?error=auth.oidc_failed")
}

func TestOIDC_SafeReturnTo(t *testing.T) {
	for in, want := range map[string]string{
		"/items/1?x=2": "/items/1?x=2", "": "/", "https://evil.example/": "/", "//evil.example/": "/", "/\\evil.example": "/",
		"evil": "/", "/a\nb": "/", "/" + strings.Repeat("a", 2048): "/",
	} {
		if got := safeReturnTo(in); got != want {
			t.Errorf("safeReturnTo(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOIDC_LinkThenSignIn(t *testing.T) {
	env := newOIDCEnv(t)
	ada := map[string]any{"sub": "ada-1", "email": "ada@example.org", "email_verified": true}

	// An unknown subject with the email of an existing account doesn't
	// sign in to it.
	wantRedirect(t, env.finish(t, env.start(t, ""), ada), "/sign-in?error=auth.oidc_account_exists")

	// Signed in another way, Ada links the provider.
	session := sessionCookieOf(env.signIn(t, "ada@example.org"))
	f := env.start(t, "?link=true&return_to=/settings", session)
	rec := env.finish(t, f, ada, session)
	wantRedirect(t, rec, "/settings")
	if sessionCookieFrom(rec) != nil || len(fakeOIDC[env.accounts]) != 1 || fakeOIDC[env.accounts][0].AccountID != testHumanAccount {
		t.Fatalf("link = %v %+v", rec.Result().Cookies(), fakeOIDC[env.accounts])
	}
	// Linking the same subject again changes nothing; linking it to
	// someone else fails.
	wantRedirect(t, env.finish(t, env.start(t, "?link=true", session), ada, session), "/")
	grace := sessionCookieOf(env.signIn(t, "grace@example.org"))
	wantRedirect(t, env.finish(t, env.start(t, "?link=true", grace), ada, grace), "/sign-in?error=auth.oidc_failed")
	// Linking needs the session that started it.
	f = env.start(t, "?link=true", session)
	wantRedirect(t, env.finish(t, f, map[string]any{"sub": "ada-2"}, grace), "/sign-in?error=auth.oidc_failed")

	// Now the subject signs in to Ada's account, whatever email it reports.
	rec = env.finish(t, env.start(t, "?return_to=//evil.example"), map[string]any{"sub": "ada-1", "email": "someone@else.example"})
	wantRedirect(t, rec, "/")
	c := sessionCookieFrom(rec)
	if c == nil || !c.HttpOnly || !c.Secure {
		t.Fatalf("session cookie = %v", rec.Result().Cookies())
	}
	var me meJSON
	if rec := env.get("/v1/me", c); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &me) != nil || me.Actor.ID != testHumanID {
		t.Fatalf("me = %d %s", rec.Code, rec.Body)
	}
	if s := env.accounts.sessions; len(s) == 0 {
		t.Fatal("no session")
	}
	for _, s := range env.accounts.sessions {
		if s.hash == hashOf(c.Value) && s.CredentialKind != "oidc" {
			t.Fatalf("credential kind = %q", s.CredentialKind)
		}
	}
}

func sessionCookieOf(token string) *http.Cookie {
	return &http.Cookie{Name: "mb_session", Value: token, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}
}

func hashOf(token string) string {
	sum := sha256.Sum256([]byte(token))
	return string(sum[:])
}

func TestOIDC_AcceptsInvitationWithAVerifiedEmail(t *testing.T) {
	env := newOIDCEnv(t)
	env.setRole(testHumanAccount, "admin")
	wantApplied(t, env.asSession(t, testHumanID, "admin", "inviteMember", map[string]any{"invitation_id": invite1, "email": "kai@example.com", "role": "member"}))

	// Without a verified email, nobody is invited.
	wantRedirect(t, env.finish(t, env.start(t, ""), map[string]any{"sub": "kai", "email": "kai@example.com", "email_verified": false}),
		"/sign-in?error=auth.oidc_not_invited")
	wantRedirect(t, env.finish(t, env.start(t, ""), map[string]any{"sub": "nobody", "email": "nobody@example.com", "email_verified": true}),
		"/sign-in?error=auth.oidc_not_invited")

	rec := env.finish(t, env.start(t, "?return_to=/welcome"), map[string]any{"sub": "kai", "email": "Kai@Example.com", "email_verified": "true"})
	wantRedirect(t, rec, "/welcome")
	acc, ok := env.accounts.accounts["kai@example.com"]
	if !ok || sessionCookieFrom(rec) == nil {
		t.Fatalf("account = %+v, cookies %v", acc, rec.Result().Cookies())
	}
	if creds := fakeOIDC[env.accounts]; len(creds) != 1 || creds[0].AccountID != acc.ID || creds[0].Subject != "kai" || creds[0].ProviderID != testOIDCProvider {
		t.Fatalf("credentials = %+v", creds)
	}
	if added := env.lastEvent(t, "member.added"); !strings.Contains(string(added.Payload), `"role": "member"`) {
		t.Fatalf("member.added = %s", added.Payload)
	}
}

func TestOIDC_RejectsBadCallbacks(t *testing.T) {
	env := newOIDCEnv(t)
	session := sessionCookieOf(env.signIn(t, "ada@example.org"))
	f := env.start(t, "?link=true", session)
	wantRedirect(t, env.finish(t, f, map[string]any{"sub": "ada-1"}, session), "/")
	failed := "/sign-in?error=auth.oidc_failed"
	ada := map[string]any{"sub": "ada-1"}

	cases := map[string]func() *httptest.ResponseRecorder{
		"state used twice": func() *httptest.ResponseRecorder {
			f := env.start(t, "")
			if rec := env.finish(t, f, ada); rec.Code != http.StatusFound || sessionCookieFrom(rec) == nil {
				t.Fatalf("first use = %d %v", rec.Code, rec.Header())
			}
			return env.finish(t, f, ada)
		},
		"another browser": func() *httptest.ResponseRecorder {
			f := env.start(t, "")
			f.browser = env.start(t, "").browser
			return env.finish(t, f, ada)
		},
		"no browser cookie": func() *httptest.ResponseRecorder {
			f := env.start(t, "")
			f.browser = &http.Cookie{Name: "other", Value: "x", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}
			return env.finish(t, f, ada)
		},
		"wrong nonce": func() *httptest.ResponseRecorder {
			return env.finish(t, env.start(t, ""), map[string]any{"sub": "ada-1", "nonce": "other"})
		},
		"wrong audience": func() *httptest.ResponseRecorder {
			return env.finish(t, env.start(t, ""), map[string]any{"sub": "ada-1", "aud": "someone-else"})
		},
		"wrong issuer": func() *httptest.ResponseRecorder {
			return env.finish(t, env.start(t, ""), map[string]any{"sub": "ada-1", "iss": "https://other.example"})
		},
		"expired token": func() *httptest.ResponseRecorder {
			return env.finish(t, env.start(t, ""), map[string]any{"sub": "ada-1", "exp": env.clock.Now().Add(-time.Minute).Unix()})
		},
		"wrong verifier": func() *httptest.ResponseRecorder {
			f := env.start(t, "")
			f.challenge = "other"
			return env.finish(t, f, ada)
		},
		"provider error": func() *httptest.ResponseRecorder {
			f := env.start(t, "")
			return env.get("/v1/auth/oidc/callback?error=access_denied&state="+f.state, f.browser)
		},
		"not a state": func() *httptest.ResponseRecorder {
			return env.get("/v1/auth/oidc/callback?code=x&state=nope")
		},
		"after 10 minutes": func() *httptest.ResponseRecorder {
			f := env.start(t, "")
			env.clock.Advance(10 * time.Minute)
			return env.finish(t, f, ada)
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			rec := run()
			wantRedirect(t, rec, failed)
			if sessionCookieFrom(rec) != nil {
				t.Fatal("a session was started")
			}
		})
	}
}
