package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/secrets"
	"github.com/meadowboard/server/internal/store"
)

// The fake's workspace OIDC providers and their audit records.
var (
	fakeOIDCProviders = map[*fakeAccounts][]store.StoredOIDCProvider{}
	fakeOIDCAudit     = map[*fakeAccounts][]string{}
)

func (f *fakeAccounts) ListOIDCProviders(_ context.Context, workspaceID string) ([]store.StoredOIDCProvider, error) {
	var out []store.StoredOIDCProvider
	for _, p := range fakeOIDCProviders[f] {
		if p.WorkspaceID == nil || *p.WorkspaceID == workspaceID {
			out = append(out, p)
		}
	}
	return out, nil
}

func (f *fakeAccounts) GetOIDCProvider(_ context.Context, id string) (store.StoredOIDCProvider, error) {
	for _, p := range fakeOIDCProviders[f] {
		if p.ID == id {
			return p, nil
		}
	}
	return store.StoredOIDCProvider{}, store.ErrNotFound
}

func (f *fakeAccounts) AddWorkspaceOIDCProvider(_ context.Context, p store.StoredOIDCProvider, limit int, c store.OIDCProviderChange) (store.StoredOIDCProvider, error) {
	own := 0
	for _, old := range fakeOIDCProviders[f] {
		if old.WorkspaceID != nil && *old.WorkspaceID == *p.WorkspaceID {
			own++
		}
		if old.Issuer == p.Issuer && (old.WorkspaceID == nil || *old.WorkspaceID == *p.WorkspaceID) {
			return store.StoredOIDCProvider{}, store.ErrDuplicate
		}
	}
	if own >= limit {
		return store.StoredOIDCProvider{}, store.ErrLimitReached
	}
	p.CreatedAt, p.UpdatedAt = c.At, c.At
	fakeOIDCProviders[f] = append(fakeOIDCProviders[f], p)
	fakeOIDCAudit[f] = append(fakeOIDCAudit[f], "added "+p.Name+" by "+c.ActorID)
	return p, nil
}

func (f *fakeAccounts) UpdateWorkspaceOIDCProvider(_ context.Context, p store.StoredOIDCProvider, c store.OIDCProviderChange) (store.StoredOIDCProvider, error) {
	list := fakeOIDCProviders[f]
	i := slices.IndexFunc(list, func(o store.StoredOIDCProvider) bool {
		return o.ID == p.ID && o.WorkspaceID != nil && *o.WorkspaceID == *p.WorkspaceID
	})
	if i < 0 {
		return store.StoredOIDCProvider{}, store.ErrNotFound
	}
	if slices.ContainsFunc(list, func(o store.StoredOIDCProvider) bool {
		return o.ID != p.ID && o.Issuer == p.Issuer && (o.WorkspaceID == nil || *o.WorkspaceID == *p.WorkspaceID)
	}) {
		return store.StoredOIDCProvider{}, store.ErrDuplicate
	}
	p.CreatedAt, p.UpdatedAt = list[i].CreatedAt, c.At
	list[i] = p
	audit := "updated " + p.Name
	if c.SecretChanged {
		audit += ", secret changed"
	}
	fakeOIDCAudit[f] = append(fakeOIDCAudit[f], audit)
	return p, nil
}

func (f *fakeAccounts) RemoveWorkspaceOIDCProvider(_ context.Context, workspaceID, id string, _ store.OIDCProviderChange) error {
	n := len(fakeOIDCProviders[f])
	fakeOIDCProviders[f] = slices.DeleteFunc(fakeOIDCProviders[f], func(o store.StoredOIDCProvider) bool {
		return o.ID == id && o.WorkspaceID != nil && *o.WorkspaceID == workspaceID
	})
	if len(fakeOIDCProviders[f]) == n {
		return store.ErrNotFound
	}
	fakeOIDCAudit[f] = append(fakeOIDCAudit[f], "removed "+id)
	return nil
}

type providerList struct {
	Providers   []oidcProviderAdminJSON `json:"providers"`
	RedirectURI string                  `json:"redirect_uri"`
}

// newWorkspaceOIDCEnv is an OIDC env with no deployment provider, a
// secret key, and an admin signed in.
func newWorkspaceOIDCEnv(t *testing.T) (*oidcEnv, string) {
	t.Helper()
	env := newOIDCEnv(t)
	key, err := secrets.ParseKey(secrets.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	env.api.opts.SecretKey = key
	env.api.opts.OIDCWorkspaceClient = env.idp.srv.Client()
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}
	return env, env.signIn(t, "ada@example.org")
}

func (e *oidcEnv) admin(t *testing.T, cookie, method, path, body string) *http.Response {
	t.Helper()
	return e.do(method, path, body, cookie, "https://example.com").Result()
}

func decodeInto[T any](t *testing.T, res *http.Response, status int) T {
	t.Helper()
	var out T
	if res.StatusCode != status {
		var body map[string]any
		_ = json.NewDecoder(res.Body).Decode(&body)
		t.Fatalf("status = %d, want %d: %v", res.StatusCode, status, body)
	}
	if status != http.StatusNoContent {
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestWorkspaceOIDCProviders_AddSignInChangeAndRemove(t *testing.T) {
	env, ada := newWorkspaceOIDCEnv(t)
	idp := env.idp.srv.URL

	list := decodeInto[providerList](t, env.admin(t, ada, http.MethodGet, "/v1/oidc-providers", ""), http.StatusOK)
	if len(list.Providers) != 1 || list.Providers[0].Source != "deployment" || list.Providers[0].HasClientSecret || list.RedirectURI != "https://example.com/v1/auth/oidc/callback" {
		t.Fatalf("list = %+v", list)
	}
	// The deployment provider uses the fake IdP's issuer already.
	assertProblem(t, env.do(http.MethodPost, "/v1/oidc-providers", `{"name":"Again","issuer":"`+idp+`","client_id":"x"}`, ada, "https://example.com"),
		http.StatusConflict, "oidc_provider.issuer_taken")
	env.api.opts.OIDCProviders = nil

	added := decodeInto[oidcProviderAdminJSON](t, env.admin(t, ada, http.MethodPost, "/v1/oidc-providers",
		`{"name":"  Acme SSO ","issuer":"`+idp+`","client_id":"meadowboard","client_secret":"s3cret"}`), http.StatusCreated)
	if added.Source != "workspace" || added.Name != "Acme SSO" || !added.HasClientSecret || added.Issuer != idp {
		t.Fatalf("added = %+v", added)
	}
	stored, _ := env.accounts.GetOIDCProvider(t.Context(), added.ID)
	if strings.Contains(stored.SecretRef, "s3cret") || stored.SecretRef == store.OIDCSecretNone {
		t.Fatalf("secret stored as %q", stored.SecretRef)
	}

	// People can sign in with it on this workspace.
	rec := env.get("/v1/auth/oidc/providers")
	if !strings.Contains(rec.Body.String(), `"name":"Acme SSO"`) {
		t.Fatalf("sign-in list = %s", rec.Body)
	}
	rec = env.get("/v1/auth/oidc/" + added.ID + "/start")
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), idp+"/authorize?") {
		t.Fatalf("start = %d %s", rec.Code, rec.Header().Get("Location"))
	}

	// Renaming keeps the secret; the token endpoint still accepts it.
	renamed := decodeInto[oidcProviderAdminJSON](t, env.admin(t, ada, http.MethodPut, "/v1/oidc-providers/"+added.ID,
		`{"name":"Acme","issuer":"`+idp+`","client_id":"meadowboard"}`), http.StatusOK)
	if renamed.Name != "Acme" || !renamed.HasClientSecret {
		t.Fatalf("renamed = %+v", renamed)
	}
	again, _ := env.accounts.GetOIDCProvider(t.Context(), added.ID)
	if again.SecretRef != stored.SecretRef {
		t.Fatal("renaming changed the stored secret")
	}
	cfg, err := env.api.findOIDCProvider(t.Context(), Workspace{ID: *again.WorkspaceID}, added.ID)
	if err != nil || cfg.ClientSecret != "s3cret" {
		t.Fatalf("findOIDCProvider = %+v, %v", cfg, err)
	}
	// A null secret makes it a public client.
	public := decodeInto[oidcProviderAdminJSON](t, env.admin(t, ada, http.MethodPut, "/v1/oidc-providers/"+added.ID,
		`{"name":"Acme","issuer":"`+idp+`","client_id":"meadowboard","client_secret":null}`), http.StatusOK)
	if public.HasClientSecret {
		t.Fatalf("public = %+v", public)
	}

	if res := env.admin(t, ada, http.MethodDelete, "/v1/oidc-providers/"+added.ID, ""); res.StatusCode != http.StatusNoContent {
		t.Fatalf("remove = %d", res.StatusCode)
	}
	if rec := env.get("/v1/auth/oidc/" + added.ID + "/start"); rec.Code != http.StatusNotFound {
		t.Fatalf("start after removal = %d", rec.Code)
	}
	want := []string{"added Acme SSO by " + testHumanID, "updated Acme", "updated Acme, secret changed", "removed " + added.ID}
	if got := fakeOIDCAudit[env.accounts]; !slices.Equal(got, want) {
		t.Fatalf("audit = %q, want %q", got, want)
	}
}

func TestWorkspaceOIDCProviders_KeepsSecretsForTheirIssuer(t *testing.T) {
	env, ada := newWorkspaceOIDCEnv(t)
	env.api.opts.OIDCProviders = nil
	other := newFakeIdP(t, env.clock.Now)
	env.api.opts.OIDCWorkspaceClient = other.srv.Client()
	// Both fakes trust the same test CA, so one client reaches either.
	added := decodeInto[oidcProviderAdminJSON](t, env.admin(t, ada, http.MethodPost, "/v1/oidc-providers",
		`{"name":"SSO","issuer":"`+env.idp.srv.URL+`","client_id":"meadowboard","client_secret":"s3cret"}`), http.StatusCreated)
	moved := decodeInto[oidcProviderAdminJSON](t, env.admin(t, ada, http.MethodPut, "/v1/oidc-providers/"+added.ID,
		`{"name":"SSO","issuer":"`+other.srv.URL+`","client_id":"meadowboard"}`), http.StatusOK)
	if moved.HasClientSecret {
		t.Fatal("a secret was kept for another issuer")
	}
}

func TestWorkspaceOIDCProviders_Rejects(t *testing.T) {
	env, ada := newWorkspaceOIDCEnv(t)
	env.api.opts.OIDCProviders = nil
	idp := env.idp.srv.URL
	post := func(body string) *http.Response {
		return env.admin(t, ada, http.MethodPost, "/v1/oidc-providers", body)
	}
	for _, tc := range []struct {
		body, pointer string
	}{
		{`{"name":"","issuer":"` + idp + `","client_id":"x"}`, "/name"},
		{`{"name":"SSO","issuer":"ftp://sso.example.com","client_id":"x"}`, "/issuer"},
		{`{"name":"SSO","issuer":"https://user@sso.example.com","client_id":"x"}`, "/issuer"},
		{`{"name":"SSO","issuer":"https://sso.example.com?x=1","client_id":"x"}`, "/issuer"},
		{`{"name":"SSO","issuer":"` + idp + `","client_id":""}`, "/client_id"},
		{`{"name":"SSO","issuer":"` + idp + `","client_id":"x","client_secret":""}`, "/client_secret"},
		{`{"name":"SSO","issuer":"` + idp + `","client_id":"x","client_secret":5}`, "/client_secret"},
	} {
		res := post(tc.body)
		var p struct {
			ReasonKey string `json:"reason_key"`
			Detail    string `json:"detail"`
		}
		_ = json.NewDecoder(res.Body).Decode(&p)
		if res.StatusCode != http.StatusBadRequest || p.Detail != tc.pointer {
			t.Errorf("%s = %d %+v, want 400 %s", tc.body, res.StatusCode, p, tc.pointer)
		}
	}
	assertProblem(t, env.do(http.MethodPost, "/v1/oidc-providers", `{"name":"SSO","issuer":"http://sso.example.com","client_id":"x"}`, ada, "https://example.com"),
		http.StatusUnprocessableEntity, "oidc_provider.issuer_not_allowed")
	assertProblem(t, env.do(http.MethodPost, "/v1/oidc-providers", `{"name":"SSO","issuer":"https://127.0.0.1:1","client_id":"x"}`, ada, "https://example.com"),
		http.StatusUnprocessableEntity, "oidc_provider.unreachable")
	// Without a test client, private addresses such as the fake's are refused.
	env.api.opts.OIDCWorkspaceClient = nil
	assertProblem(t, env.do(http.MethodPost, "/v1/oidc-providers", `{"name":"SSO","issuer":"`+idp+`","client_id":"x"}`, ada, "https://example.com"),
		http.StatusUnprocessableEntity, "oidc_provider.unreachable")
	env.api.opts.OIDCWorkspaceClient = env.idp.srv.Client()
	env.api.opts.SecretKey = nil
	assertProblem(t, env.do(http.MethodPost, "/v1/oidc-providers", `{"name":"SSO","issuer":"`+idp+`","client_id":"x","client_secret":"s"}`, ada, "https://example.com"),
		http.StatusUnprocessableEntity, "oidc_provider.secret_key_missing")
	// A public client needs no secret key.
	decodeInto[oidcProviderAdminJSON](t, post(`{"name":"SSO","issuer":"`+idp+`","client_id":"x"}`), http.StatusCreated)
}

func TestWorkspaceOIDCProviders_OnlyAdminsAndOnlyTheirOwn(t *testing.T) {
	env, ada := newWorkspaceOIDCEnv(t)
	env.api.opts.OIDCProviders = nil
	added := decodeInto[oidcProviderAdminJSON](t, env.admin(t, ada, http.MethodPost, "/v1/oidc-providers",
		`{"name":"SSO","issuer":"`+env.idp.srv.URL+`","client_id":"meadowboard"}`), http.StatusCreated)

	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "member"}
	grace := env.signIn(t, "grace@example.org")
	assertProblem(t, env.do(http.MethodGet, "/v1/oidc-providers", "", grace, ""), http.StatusForbidden, "permission.denied")
	assertProblem(t, env.do(http.MethodDelete, "/v1/oidc-providers/"+added.ID, "", grace, "https://example.com"), http.StatusForbidden, "permission.denied")

	// Another workspace's provider can't be changed, nor used to sign in.
	elsewhere := "0193a5e0-0000-7000-8000-0000000e0f01"
	otherWS := "0193a5e0-0000-7000-8000-00000000ffff"
	fakeOIDCProviders[env.accounts] = append(fakeOIDCProviders[env.accounts], store.StoredOIDCProvider{
		OIDCProvider: store.OIDCProvider{ID: elsewhere, Name: "Theirs", Issuer: "https://idp.other.example", ClientID: "c"},
		WorkspaceID:  &otherWS, SecretRef: store.OIDCSecretNone})
	assertProblem(t, env.do(http.MethodDelete, "/v1/oidc-providers/"+elsewhere, "", ada, "https://example.com"), http.StatusNotFound, "oidc_provider.not_found")
	assertProblem(t, env.do(http.MethodPut, "/v1/oidc-providers/"+elsewhere, `{"name":"Mine","issuer":"https://idp.other.example","client_id":"c"}`, ada, "https://example.com"),
		http.StatusNotFound, "oidc_provider.not_found")
	if rec := env.get("/v1/auth/oidc/" + elsewhere + "/start"); rec.Code != http.StatusNotFound {
		t.Fatalf("start with another workspace's provider = %d", rec.Code)
	}
	if strings.Contains(env.get("/v1/auth/oidc/providers").Body.String(), "Theirs") {
		t.Fatal("another workspace's provider is listed")
	}
}
