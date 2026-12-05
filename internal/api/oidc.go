package api

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/meadowboard/server/internal/netguard"
	"github.com/meadowboard/server/internal/secrets"
	"github.com/meadowboard/server/internal/store"
)

// OIDCProvider is an OIDC identity provider configured for the deployment
// (MB_OIDC_PROVIDERS), with the id it has in the control plane.
type OIDCProvider struct {
	ID           string
	Name         string
	Issuer       string
	ClientID     string
	ClientSecret string // empty for a public client
	// Workspace is true for a workspace's own provider, whose requests
	// stay out of the server's network (see oidcHTTPClient).
	Workspace bool
}

// OIDC sign-in (specs/auth.md, OIDC).
const (
	oidcValidity     = 10 * time.Minute
	oidcCookie       = "mb_oidc"
	oidcCallbackPath = "/v1/auth/oidc/callback"
)

// oidcClients holds the providers' discovered configuration, by issuer and
// whether it is a workspace's. A
// provider is discovered on first use, and again after a failure.
type oidcClients struct {
	mu        sync.Mutex
	providers map[string]*oidc.Provider
}

// oidcHTTPClient returns the client for a provider's requests. A
// workspace's own provider was chosen by its admins, so its requests may
// only reach public addresses, unless the operator trusts the network
// with MB_OIDC_ALLOW_HTTP.
func (a *API) oidcHTTPClient(workspace bool) *http.Client {
	switch {
	case workspace && a.opts.OIDCWorkspaceClient != nil:
		return a.opts.OIDCWorkspaceClient
	case workspace && !a.opts.OIDCAllowHTTP:
		return netguard.Client(10 * time.Second)
	case a.opts.OIDCClient != nil:
		return a.opts.OIDCClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (a *API) oidcContext(ctx context.Context, workspace bool) context.Context {
	return oidc.ClientContext(ctx, a.oidcHTTPClient(workspace))
}

// oidcProvider returns a provider people can use on the workspace, a
// configured deployment one or the workspace's own, and its discovered
// configuration. It returns store.ErrNotFound for any other.
func (a *API) oidcProvider(ctx context.Context, ws Workspace, id string) (OIDCProvider, *oidc.Provider, error) {
	cfg, err := a.findOIDCProvider(ctx, ws, id)
	if err != nil {
		return cfg, nil, err
	}
	a.oidc.mu.Lock()
	defer a.oidc.mu.Unlock()
	key := cfg.Issuer
	if cfg.Workspace {
		key = "workspace " + key
	}
	if p, ok := a.oidc.providers[key]; ok {
		return cfg, p, nil
	}
	p, err := oidc.NewProvider(a.oidcContext(ctx, cfg.Workspace), cfg.Issuer)
	if err != nil {
		return cfg, nil, err
	}
	if a.oidc.providers == nil {
		a.oidc.providers = map[string]*oidc.Provider{}
	}
	a.oidc.providers[key] = p
	return cfg, p, nil
}

// findOIDCProvider returns a provider people can use on the workspace,
// with its client secret, or store.ErrNotFound.
func (a *API) findOIDCProvider(ctx context.Context, ws Workspace, id string) (OIDCProvider, error) {
	if i := slices.IndexFunc(a.opts.OIDCProviders, func(p OIDCProvider) bool { return p.ID == id }); i >= 0 {
		return a.opts.OIDCProviders[i], nil
	}
	stored, err := a.opts.Accounts.GetOIDCProvider(ctx, id)
	if err != nil {
		return OIDCProvider{}, err
	}
	if stored.WorkspaceID == nil || *stored.WorkspaceID != ws.ID {
		return OIDCProvider{}, store.ErrNotFound
	}
	cfg := OIDCProvider{ID: stored.ID, Name: stored.Name, Issuer: stored.Issuer, ClientID: stored.ClientID, Workspace: true}
	if stored.SecretRef != store.OIDCSecretNone {
		if a.opts.SecretKey == nil {
			return cfg, secrets.ErrUndecryptable
		}
		if cfg.ClientSecret, err = a.opts.SecretKey.Open(stored.SecretRef, oidcSecretPurpose(ws.ID, stored.ID)); err != nil {
			return cfg, err
		}
	}
	return cfg, nil
}

func oauth2Config(r *http.Request, cfg OIDCProvider, p *oidc.Provider) *oauth2.Config {
	return &oauth2.Config{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, Endpoint: p.Endpoint(),
		RedirectURL: issuer(r) + oidcCallbackPath, Scopes: []string{oidc.ScopeOpenID, "email", "profile"}}
}

// oidcState is the server's side of a sign-in in progress.
type oidcState struct {
	ProviderID string `json:"provider_id"`
	Verifier   string `json:"verifier"`
	Nonce      string `json:"nonce"`
	ReturnTo   string `json:"return_to"`
	// Browser is the SHA-256 of the mb_oidc cookie, which ties the
	// callback to the browser that started the sign-in.
	Browser []byte `json:"browser"`
}

// safeReturnTo returns s if it is a path on this host, otherwise "/".
func safeReturnTo(s string) string {
	if !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") || strings.ContainsAny(s, "\\\x00\r\n\t") || len(s) > 2048 {
		return "/"
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "/"
	}
	return s
}

func randomToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

type oidcProviderJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// listOidcProviders is GET /v1/auth/oidc/providers.
func (a *API) listOidcProviders(w http.ResponseWriter, r *http.Request) {
	if !a.signInAvailable(w, r) {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	list, err := a.workspaceOIDCProviders(r, ws)
	if err != nil {
		a.internalError(w, r, "list oidc providers", err)
		return
	}
	out := make([]oidcProviderJSON, 0, len(list))
	for _, p := range list {
		out = append(out, oidcProviderJSON{ID: p.ID, Name: p.Name})
	}
	slices.SortFunc(out, func(x, y oidcProviderJSON) int { return cmp.Or(cmp.Compare(x.Name, y.Name), cmp.Compare(x.ID, y.ID)) })
	writeJSON(w, http.StatusOK, map[string]any{"providers": out})
}

// redirect answers 302 without a body.
func redirect(w http.ResponseWriter, location string) {
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusFound)
}

// oidcFailed sends the browser back to the sign-in page with a reason.
func oidcFailed(w http.ResponseWriter, _ *http.Request, reasonKey string) {
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Value: "", Path: oidcCallbackPath, HttpOnly: true, Secure: true,
		SameSite: http.SameSiteLaxMode, MaxAge: -1})
	w.Header().Set("Cache-Control", "no-store")
	redirect(w, "/sign-in?error="+url.QueryEscape(reasonKey))
}

// startOidcSignIn is GET /v1/auth/oidc/{providerId}/start.
func (a *API) startOidcSignIn(w http.ResponseWriter, r *http.Request) {
	if !a.signInAvailable(w, r) {
		return
	}
	id := r.PathValue("providerId")
	ws, _ := WorkspaceFrom(r.Context())
	if !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "problem.not_found")
		return
	}
	if _, err := a.findOIDCProvider(r.Context(), ws, id); errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "problem.not_found")
		return
	} else if err != nil && !errors.Is(err, secrets.ErrUndecryptable) {
		a.internalError(w, r, "start oidc sign-in", err)
		return
	}
	now := a.opts.Clock.Now()
	c := store.AuthChallenge{ID: a.opts.IDs.NewID().String(), Kind: "oidc", WorkspaceID: ws.ID, CreatedAt: now, ExpiresAt: now.Add(oidcValidity)}
	if link := r.URL.Query().Get("link"); link == "true" || link == "1" {
		p, err := a.principalFromSession(r)
		if errors.Is(err, errUnauthenticated) {
			writeProblem(w, r, a.opts.Messages, http.StatusUnauthorized, "problem.unauthorized")
			return
		}
		if err != nil {
			a.internalError(w, r, "authenticate", err)
			return
		}
		c.AccountID, c.SessionID = &p.Actor.AccountID, &p.SessionID
	}
	cfg, provider, err := a.oidcProvider(r.Context(), ws, id)
	if err != nil {
		a.opts.Log.WarnContext(r.Context(), "oidc discovery failed", "provider", id, "err", err)
		oidcFailed(w, r, "auth.oidc_failed")
		return
	}
	browser := randomToken()
	sum := sha256.Sum256([]byte(browser))
	st := oidcState{ProviderID: id, Verifier: oauth2.GenerateVerifier(), Nonce: randomToken(), ReturnTo: safeReturnTo(r.URL.Query().Get("return_to")),
		Browser: sum[:]}
	if c.State, err = json.Marshal(st); err != nil {
		a.internalError(w, r, "start oidc sign-in", err)
		return
	}
	if err := a.opts.Accounts.SaveAuthChallenge(r.Context(), c); err != nil {
		a.internalError(w, r, "start oidc sign-in", err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Value: browser, Path: oidcCallbackPath, HttpOnly: true, Secure: true,
		SameSite: http.SameSiteLaxMode, MaxAge: int(oidcValidity / time.Second)})
	w.Header().Set("Cache-Control", "no-store")
	redirect(w, oauth2Config(r, cfg, provider).AuthCodeURL(c.ID, oauth2.S256ChallengeOption(st.Verifier), oidc.Nonce(st.Nonce)))
}

// oidcIdentity is what an ID token says about the person.
type oidcIdentity struct {
	Subject       string
	Email         string
	EmailVerified bool
}

// finishOidcSignIn is GET /v1/auth/oidc/callback.
func (a *API) finishOidcSignIn(w http.ResponseWriter, r *http.Request) {
	if !a.signInAvailable(w, r) {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	now := a.opts.Clock.Now()
	q := r.URL.Query()
	if !isUUID(q.Get("state")) {
		oidcFailed(w, r, "auth.oidc_failed")
		return
	}
	c, err := a.opts.Accounts.UseAuthChallenge(r.Context(), q.Get("state"), "oidc", ws.ID, now)
	if errors.Is(err, store.ErrNotFound) {
		oidcFailed(w, r, "auth.oidc_failed")
		return
	}
	if err != nil {
		a.internalError(w, r, "finish oidc sign-in", err)
		return
	}
	var st oidcState
	cookie, cookieErr := r.Cookie(oidcCookie)
	if json.Unmarshal(c.State, &st) != nil || cookieErr != nil || q.Get("error") != "" || q.Get("code") == "" {
		oidcFailed(w, r, "auth.oidc_failed")
		return
	}
	if sum := sha256.Sum256([]byte(cookie.Value)); subtle.ConstantTimeCompare(sum[:], st.Browser) != 1 {
		oidcFailed(w, r, "auth.oidc_failed")
		return
	}
	id, err := a.verifyOidcCode(r, ws, st, q.Get("code"))
	if err != nil {
		a.opts.Log.WarnContext(r.Context(), "oidc sign-in failed", "provider", st.ProviderID, "err", err)
		oidcFailed(w, r, "auth.oidc_failed")
		return
	}
	reason, p, err := a.oidcAccount(r, ws, c, st.ProviderID, id)
	if err != nil {
		a.internalError(w, r, "finish oidc sign-in", err)
		return
	}
	if reason != "" {
		oidcFailed(w, r, reason)
		return
	}
	if c.AccountID == nil && !a.startSession(w, r, ws, p, "oidc") {
		return
	}
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Value: "", Path: oidcCallbackPath, HttpOnly: true, Secure: true,
		SameSite: http.SameSiteLaxMode, MaxAge: -1})
	w.Header().Set("Cache-Control", "no-store")
	redirect(w, st.ReturnTo)
}

// verifyOidcCode exchanges the code and checks the ID token: issuer,
// audience, expiry, signature and nonce.
func (a *API) verifyOidcCode(r *http.Request, ws Workspace, st oidcState, code string) (oidcIdentity, error) {
	cfg, provider, err := a.oidcProvider(r.Context(), ws, st.ProviderID)
	if err != nil {
		return oidcIdentity{}, err
	}
	ctx := a.oidcContext(r.Context(), cfg.Workspace)
	tok, err := oauth2Config(r, cfg, provider).Exchange(ctx, code, oauth2.VerifierOption(st.Verifier))
	if err != nil {
		return oidcIdentity{}, err
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok {
		return oidcIdentity{}, errors.New("no id_token in the token response")
	}
	idt, err := provider.Verifier(&oidc.Config{ClientID: cfg.ClientID, Now: a.opts.Clock.Now}).Verify(ctx, raw)
	if err != nil {
		return oidcIdentity{}, err
	}
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(st.Nonce)) != 1 {
		return oidcIdentity{}, errors.New("the ID token's nonce doesn't match")
	}
	var claims struct {
		Email         string `json:"email"`
		EmailVerified any    `json:"email_verified"`
	}
	if err := idt.Claims(&claims); err != nil {
		return oidcIdentity{}, err
	}
	// Some providers send email_verified as a string.
	verified := claims.EmailVerified == true || claims.EmailVerified == "true"
	return oidcIdentity{Subject: idt.Subject, Email: claims.Email, EmailVerified: verified}, nil
}

// oidcAccount finds or links the account of a verified identity
// (specs/auth.md, OIDC). It returns a reason key when the sign-in fails,
// and otherwise the principal to start a session for. When linking, no
// session is started.
func (a *API) oidcAccount(r *http.Request, ws Workspace, c store.AuthChallenge, providerID string, id oidcIdentity) (string, Principal, error) {
	ctx := r.Context()
	now := a.opts.Clock.Now()
	acc, credentialID, err := a.opts.Accounts.GetAccountByOIDCSubject(ctx, providerID, id.Subject)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", Principal{}, err
	}
	known := err == nil

	if c.AccountID != nil {
		// Linking: the session that started it must still be signed in.
		p, err := a.principalFromSession(r)
		if errors.Is(err, errUnauthenticated) || (err == nil && (p.SessionID != *c.SessionID || p.Actor.AccountID != *c.AccountID)) {
			return "auth.oidc_failed", Principal{}, nil
		}
		if err != nil {
			return "", Principal{}, err
		}
		if known {
			if acc.ID != *c.AccountID {
				return "auth.oidc_failed", Principal{}, nil
			}
			return "", p, nil
		}
		err = a.opts.Accounts.AddOIDCCredential(ctx, store.OIDCCredential{ID: a.opts.IDs.NewID().String(), AccountID: *c.AccountID,
			ProviderID: providerID, Subject: id.Subject, CreatedAt: now}, ws.ID, *c.SessionID, a.opts.IDs.NewID().String())
		if errors.Is(err, store.ErrDuplicate) {
			return "auth.oidc_failed", Principal{}, nil
		}
		return "", p, err
	}

	var p Principal
	if known {
		p, err = a.sessionPrincipal(ctx, ws, acc.ID)
		if errors.Is(err, errUnauthenticated) {
			// Not a member (any more): sign in by accepting an invitation.
			p, err = a.acceptInvitation(ctx, ws, acc.Email, r.Header.Get("Accept-Language"))
		}
		if errors.Is(err, errUnauthenticated) {
			return "auth.oidc_not_invited", Principal{}, nil
		}
		if err != nil {
			return "", Principal{}, err
		}
		return "", p, a.opts.Accounts.UseOIDCCredential(ctx, credentialID, now)
	}

	// An unknown subject: only a verified email with a pending invitation
	// and no account yet creates one.
	if !id.EmailVerified || !plausibleEmail(id.Email) {
		return "auth.oidc_not_invited", Principal{}, nil
	}
	if _, err := a.opts.Accounts.GetAccountByEmail(ctx, id.Email); err == nil {
		return "auth.oidc_account_exists", Principal{}, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return "", Principal{}, err
	}
	p, err = a.acceptInvitation(ctx, ws, id.Email, r.Header.Get("Accept-Language"))
	if errors.Is(err, errUnauthenticated) {
		return "auth.oidc_not_invited", Principal{}, nil
	}
	if err != nil {
		return "", Principal{}, err
	}
	err = a.opts.Accounts.AddOIDCCredential(ctx, store.OIDCCredential{ID: a.opts.IDs.NewID().String(), AccountID: p.Actor.AccountID,
		ProviderID: providerID, Subject: id.Subject, CreatedAt: now}, ws.ID, "", a.opts.IDs.NewID().String())
	if errors.Is(err, store.ErrDuplicate) {
		// Linked by a sign-in that finished at the same time.
		return "auth.oidc_failed", Principal{}, nil
	}
	return "", p, err
}
