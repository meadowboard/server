package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/meadowboard/server/internal/appmanifest"
	"github.com/meadowboard/server/internal/auth"
	"github.com/meadowboard/server/internal/clientmeta"
	"github.com/meadowboard/server/internal/mutate"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
)

// The authorization code flow (specs/auth.md, Authorization code with
// PKCE).
const (
	oauthRequestValidity   = 10 * time.Minute
	oauthCodeValidity      = 60 * time.Second
	registrationsPerMinute = 10
	maxRedirectURIs        = 10
	maxRedirectURILength   = 2048
	maxStateLength         = 1024
	// OAuthCodePrefix starts every authorization code.
	oauthCodePrefix = "mbc_"
)

// validRedirectURI reports whether a client may register a redirect URI:
// https, a loopback http URI (RFC 8252, section 7.3), or a private-use
// scheme in reverse domain notation for native apps (section 7.1).
func validRedirectURI(s string) bool {
	if s == "" || len(s) > maxRedirectURILength {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.Fragment != "" || u.User != nil {
		return false
	}
	switch u.Scheme {
	case "https":
		return u.Host != ""
	case "http":
		return isLoopback(u)
	case "":
		return false
	default:
		return strings.Contains(u.Scheme, ".") && u.Host == ""
	}
}

// isLoopback reports whether u is an http URI on a loopback IP literal.
func isLoopback(u *url.URL) bool {
	addr, err := netip.ParseAddr(u.Hostname())
	return u.Scheme == "http" && err == nil && addr.IsLoopback() && !addr.Is4In6()
}

// redirectMatches compares a redirect URI with a registered one: exactly,
// except that a loopback URI may use any port (RFC 8252, section 7.3).
func redirectMatches(registered, given string) bool {
	if registered == given {
		return true
	}
	r, err1 := url.Parse(registered)
	g, err2 := url.Parse(given)
	return err1 == nil && err2 == nil && isLoopback(r) && isLoopback(g) && r.Hostname() == g.Hostname() &&
		r.EscapedPath() == g.EscapedPath() && r.RawQuery == g.RawQuery && g.Fragment == "" && g.User == nil
}

// redirectHost is what the consent screen shows of a redirect URI.
func redirectHost(s string) string {
	u, err := url.Parse(s)
	switch {
	case err != nil:
		return ""
	case isLoopback(u):
		return "localhost"
	case u.Scheme == "https":
		return u.Hostname()
	default:
		return u.Scheme
	}
}

type registrationError struct {
	Error       string `json:"error"`
	Description string `json:"error_description,omitempty"`
}

type registeredClientJSON struct {
	ClientID                string   `json:"client_id"`
	ClientIDIssuedAt        int64    `json:"client_id_issued_at"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
}

// registerClient is POST /oauth/register: dynamic registration of a public
// client (RFC 7591). Unknown metadata is ignored, as the RFC asks.
func (a *API) registerClient(w http.ResponseWriter, r *http.Request) {
	if !a.limits.allow(w, r, a.opts.Messages, "ip:"+a.clientIP(r), a.limits.registrations) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	var in struct {
		ClientName              string   `json:"client_name"`
		RedirectURIs            []string `json:"redirect_uris"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
		GrantTypes              []string `json:"grant_types"`
		ResponseTypes           []string `json:"response_types"`
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") ||
		json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTokenRequestBytes)).Decode(&in) != nil {
		writeJSON(w, http.StatusBadRequest, registrationError{Error: "invalid_client_metadata"})
		return
	}
	name := strings.TrimSpace(in.ClientName)
	switch {
	case name == "" || utf8.RuneCountInString(name) > 100:
		writeJSON(w, http.StatusBadRequest, registrationError{"invalid_client_metadata", "client_name must have 1 to 100 characters"})
		return
	case in.TokenEndpointAuthMethod != "" && in.TokenEndpointAuthMethod != "none":
		writeJSON(w, http.StatusBadRequest, registrationError{"invalid_client_metadata", "only public clients (token_endpoint_auth_method none) can register"})
		return
	case !subset(in.GrantTypes, []string{"authorization_code", "refresh_token"}) || !subset(in.ResponseTypes, []string{"code"}):
		writeJSON(w, http.StatusBadRequest, registrationError{"invalid_client_metadata", "only the authorization_code and refresh_token grants are supported"})
		return
	case len(in.RedirectURIs) == 0 || len(in.RedirectURIs) > maxRedirectURIs || !all(in.RedirectURIs, validRedirectURI):
		writeJSON(w, http.StatusBadRequest, registrationError{"invalid_redirect_uri", "redirect URIs must use https, a loopback http address or a private-use scheme"})
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	id := a.opts.IDs.NewID().String()
	now := a.opts.Clock.Now()
	uris := slices.Compact(slices.Clone(in.RedirectURIs))
	if err := ws.DB.RegisterOAuthClient(r.Context(), id, name, uris, now); err != nil {
		a.internalError(w, r, "register oauth client", err)
		return
	}
	writeJSON(w, http.StatusCreated, registeredClientJSON{ClientID: id, ClientIDIssuedAt: now.Unix(), ClientName: name, RedirectURIs: uris,
		TokenEndpointAuthMethod: "none", GrantTypes: []string{"authorization_code", "refresh_token"}, ResponseTypes: []string{"code"}})
}

func subset(s, of []string) bool {
	return all(s, func(v string) bool { return slices.Contains(of, v) })
}

func all(s []string, ok func(string) bool) bool {
	for _, v := range s {
		if !ok(v) {
			return false
		}
	}
	return true
}

// authorizeClient is a client as the authorization endpoint sees it.
type authorizeClient struct {
	ID           string
	Kind         string // registered, metadata_document or app
	Name         string
	RedirectURIs []string
	LogoURI      string
	// AppID and AppHost are set for installed apps: the app actor and
	// the host of the manifest's base_url.
	AppID   string
	AppHost string
}

// summary is the client as the consent page and the connections list
// show it.
func (c authorizeClient) summary() oauthClientSummaryJSON {
	j := oauthClientSummaryJSON{ClientID: c.ID, Name: c.Name, Kind: c.Kind}
	if c.Kind == "app" {
		host := c.AppHost
		j.ClientHost, j.AppID = &host, c.AppID
	}
	if c.Kind == "metadata_document" {
		if u, err := url.Parse(c.ID); err == nil {
			host := u.Hostname()
			j.ClientHost = &host
		}
		if c.LogoURI != "" {
			logo := c.LogoURI
			j.LogoURI = &logo
		}
	}
	return j
}

// lookupAuthorizeClient finds the client of an authorization request, or
// returns ok false when there is no usable client with that id.
func (a *API) lookupAuthorizeClient(ctx context.Context, ws Workspace, clientID string) (authorizeClient, bool, error) {
	if clientmeta.IsClientIDURL(clientID) {
		return a.metadataDocumentClient(ctx, clientID)
	}
	if _, err := uuid.Parse(clientID); err != nil {
		return authorizeClient{}, false, nil
	}
	c, err := ws.DB.GetOAuthClient(ctx, clientID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (c.Revoked || (c.Kind != "registered" && c.Kind != "app"))) {
		return authorizeClient{}, false, nil
	}
	if err != nil {
		return authorizeClient{}, false, err
	}
	if c.Kind == "app" {
		return appAuthorizeClient(ctx, ws, c)
	}
	return authorizeClient{ID: c.ID, Kind: c.Kind, Name: c.Name, RedirectURIs: c.RedirectURIs}, true, nil
}

// appAuthorizeClient is an installed app's client. Its redirect URIs
// are those of the installed manifest; an app that declares none, or is
// no longer installed, can't use the authorization endpoint.
func appAuthorizeClient(ctx context.Context, ws Workspace, c store.OAuthClient) (authorizeClient, bool, error) {
	app, err := ws.DB.GetInstalledApp(ctx, c.ActorID)
	if errors.Is(err, store.ErrNotFound) {
		return authorizeClient{}, false, nil
	}
	if err != nil {
		return authorizeClient{}, false, err
	}
	var m appmanifest.Manifest
	if err := json.Unmarshal(app.Manifest, &m); err != nil {
		return authorizeClient{}, false, err
	}
	uris := m.AbsoluteRedirectURIs()
	base, err := url.Parse(m.BaseURL)
	if len(uris) == 0 || err != nil {
		return authorizeClient{}, false, nil
	}
	return authorizeClient{ID: c.ID, Kind: "app", Name: app.AppKey, RedirectURIs: uris, AppID: app.ActorID, AppHost: base.Hostname()}, true, nil
}

// metadataDocumentClient fetches and checks a client ID metadata
// document. It holds the client to the same rules as registration: a
// public client with a name and valid redirect URIs.
func (a *API) metadataDocumentClient(ctx context.Context, id string) (authorizeClient, bool, error) {
	doc, err := a.opts.ClientMetadata.Fetch(ctx, id, a.opts.Clock.Now())
	if err != nil {
		a.opts.Log.InfoContext(ctx, "client metadata document refused", "client_id", id, "error", err)
		return authorizeClient{}, false, nil
	}
	name := strings.TrimSpace(doc.ClientName)
	if name == "" || utf8.RuneCountInString(name) > 100 ||
		(doc.TokenEndpointAuthMethod != "" && doc.TokenEndpointAuthMethod != "none") ||
		!subset(doc.GrantTypes, []string{"authorization_code", "refresh_token"}) || !subset(doc.ResponseTypes, []string{"code"}) ||
		len(doc.RedirectURIs) == 0 || len(doc.RedirectURIs) > maxRedirectURIs || !all(doc.RedirectURIs, validRedirectURI) {
		a.opts.Log.InfoContext(ctx, "client metadata document refused", "client_id", id, "error", "metadata not allowed")
		return authorizeClient{}, false, nil
	}
	c := authorizeClient{ID: id, Kind: "metadata_document", Name: name, RedirectURIs: doc.RedirectURIs}
	if u, err := url.Parse(doc.LogoURI); err == nil && u.Scheme == "https" && u.Host != "" && len(doc.LogoURI) <= maxRedirectURILength {
		c.LogoURI = doc.LogoURI
	}
	return c, true, nil
}

// issuer is the authorization server's issuer, the workspace host
// (specs/auth.md, Discovery).
func issuer(r *http.Request) string { return "https://" + r.Host }

// withParams returns the redirect URI with the parameters added.
func withParams(redirectURI string, params url.Values) string {
	u, err := url.Parse(redirectURI)
	if err != nil {
		return redirectURI
	}
	q := u.Query()
	for k, v := range params {
		q[k] = v
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// authorize is GET /oauth/authorize. It validates the request, stores it
// and sends the browser to the web client's consent page. Without a valid
// client and redirect URI it shows an error and never redirects.
func (a *API) authorize(w http.ResponseWriter, r *http.Request) {
	if !a.limits.allow(w, r, a.opts.Messages, "ip:"+a.clientIP(r), a.limits.requests) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	q := r.URL.Query()
	for _, vs := range q {
		if len(vs) > 1 {
			writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "oauth.request_invalid")
			return
		}
	}
	ws, _ := WorkspaceFrom(r.Context())
	client, ok, err := a.lookupAuthorizeClient(r.Context(), ws, q.Get("client_id"))
	if err != nil {
		a.internalError(w, r, "authorize", err)
		return
	}
	if !ok {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "oauth.client_invalid")
		return
	}
	redirectURI := q.Get("redirect_uri")
	if !slices.ContainsFunc(client.RedirectURIs, func(u string) bool { return redirectMatches(u, redirectURI) }) {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "oauth.redirect_uri_invalid")
		return
	}
	// From here on, errors go back to the client.
	state := q.Get("state")
	fail := func(code string) {
		params := url.Values{"error": {code}, "iss": {issuer(r)}}
		if state != "" {
			params.Set("state", state)
		}
		http.Redirect(w, r, withParams(redirectURI, params), http.StatusFound)
	}
	challenge := q.Get("code_challenge")
	switch {
	case q.Get("response_type") != "code":
		fail("unsupported_response_type")
		return
	case q.Get("code_challenge_method") != "S256" || !validCodeChallenge(challenge) || len(state) > maxStateLength:
		fail("invalid_request")
		return
	}
	resource := q.Get("resource")
	if resource != issuer(r)+"/v1" && resource != issuer(r)+"/mcp" {
		fail("invalid_target")
		return
	}
	scopes := strings.Fields(q.Get("scope"))
	if !subset(scopes, auth.Scopes) {
		fail("invalid_scope")
		return
	}
	if len(scopes) == 0 {
		scopes = auth.Scopes
	}
	scopes = slices.Compact(slices.Sorted(slices.Values(scopes)))
	now := a.opts.Clock.Now()
	req := store.OAuthRequest{ID: a.opts.IDs.NewID().String(), Client: client.ID, RedirectURI: redirectURI, CodeChallenge: challenge,
		Scopes: scopes, Resource: resource, CreatedAt: now, ExpiresAt: now.Add(oauthRequestValidity)}
	if state != "" {
		req.State = &state
	}
	if err := ws.DB.InsertOAuthRequest(r.Context(), req); err != nil {
		a.internalError(w, r, "store authorization request", err)
		return
	}
	http.Redirect(w, r, "/authorize?request="+url.QueryEscape(req.ID), http.StatusFound)
}

// validCodeChallenge checks an S256 code challenge: the base64url
// SHA-256 of the verifier, 43 characters.
func validCodeChallenge(s string) bool {
	b, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil && len(b) == 32
}

type oauthClientSummaryJSON struct {
	ClientID   string  `json:"client_id"`
	Name       string  `json:"name"`
	ClientHost *string `json:"client_host"`
	LogoURI    *string `json:"logo_uri"`
	Kind       string  `json:"kind"`
	AppID      string  `json:"app_id,omitempty"`
}

type oauthRequestJSON struct {
	ID           string                 `json:"id"`
	Client       oauthClientSummaryJSON `json:"client"`
	RedirectHost string                 `json:"redirect_host"`
	Scopes       []string               `json:"scopes"`
	Resource     string                 `json:"resource"`
	ExpiresAt    time.Time              `json:"expires_at"`
}

// pendingOAuthRequest returns the undecided, unexpired request of the
// path and its client for a person signed in with a session. It answers
// the problem itself and returns ok false otherwise.
func (a *API) pendingOAuthRequest(w http.ResponseWriter, r *http.Request) (Principal, store.OAuthRequest, authorizeClient, bool) {
	p, _ := PrincipalFrom(r.Context())
	if p.SessionID == "" {
		writeProblem(w, r, a.opts.Messages, http.StatusUnauthorized, "problem.unauthorized")
		return Principal{}, store.OAuthRequest{}, authorizeClient{}, false
	}
	ws, _ := WorkspaceFrom(r.Context())
	id := r.PathValue("requestId")
	var req store.OAuthRequest
	err := store.ErrNotFound
	if isUUID(id) {
		req, err = ws.DB.GetOAuthRequest(r.Context(), id)
	}
	if err == nil && (req.DecidedAt != nil || !req.ExpiresAt.After(a.opts.Clock.Now())) {
		err = store.ErrNotFound
	}
	var client authorizeClient
	if err == nil {
		var ok bool
		client, ok, err = a.lookupAuthorizeClient(r.Context(), ws, req.Client)
		if err == nil && !ok {
			err = store.ErrNotFound // the client was deleted meanwhile
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "oauth.request_not_found")
		return Principal{}, store.OAuthRequest{}, authorizeClient{}, false
	}
	if err != nil {
		a.internalError(w, r, "read authorization request", err)
		return Principal{}, store.OAuthRequest{}, authorizeClient{}, false
	}
	return p, req, client, true
}

// getOAuthRequest is GET /v1/oauth/requests/{requestId}.
func (a *API) getOAuthRequest(w http.ResponseWriter, r *http.Request) {
	_, req, client, ok := a.pendingOAuthRequest(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, oauthRequestJSON{ID: req.ID, RedirectHost: redirectHost(req.RedirectURI), Scopes: req.Scopes,
		Resource: req.Resource, ExpiresAt: req.ExpiresAt.UTC(),
		Client: client.summary()})
}

type redirectJSON struct {
	RedirectTo string `json:"redirect_to"`
}

// approveOAuthRequest is POST /v1/oauth/requests/{requestId}/approve.
func (a *API) approveOAuthRequest(w http.ResponseWriter, r *http.Request) {
	p, req, client, ok := a.pendingOAuthRequest(w, r)
	if !ok {
		return
	}
	var in struct {
		Scopes   []string `json:"scopes"`
		AgentID  *string  `json:"agent_id"`
		NewAgent *struct {
			AgentID     string `json:"agent_id"`
			DisplayName string `json:"display_name"`
		} `json:"new_agent"`
	}
	if !a.decodeJSONBody(w, r, &in, false) {
		return
	}
	switch {
	case in.Scopes == nil:
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/scopes")
		return
	case client.Kind == "app" && (in.AgentID != nil || in.NewAgent != nil),
		client.Kind != "app" && (in.AgentID == nil) == (in.NewAgent == nil):
		// An app acts itself; any other client acts as one of the
		// person's agents.
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/agent_id")
		return
	case len(in.Scopes) == 0 || !subset(in.Scopes, req.Scopes):
		writeProblemDetail(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "oauth.scopes_invalid", "/scopes")
		return
	}
	scopes := slices.Compact(slices.Sorted(slices.Values(in.Scopes)))
	ws, _ := WorkspaceFrom(r.Context())
	var agentID string
	if client.Kind == "app" {
		agentID = client.AppID
	} else if in.NewAgent != nil {
		id, ok := a.createConsentAgent(w, r, p, ws, in.NewAgent.AgentID, in.NewAgent.DisplayName, scopes)
		if !ok {
			return
		}
		agentID = id
	} else {
		agentID = *in.AgentID
		if ok, err := a.ownsActiveAgent(r.Context(), ws, p, agentID); err != nil {
			a.internalError(w, r, "check agent", err)
			return
		} else if !ok {
			writeProblemDetail(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "oauth.agent_invalid", "/agent_id")
			return
		}
	}
	code, err := auth.NewSecret(oauthCodePrefix)
	if err != nil {
		a.internalError(w, r, "new authorization code", err)
		return
	}
	now := a.opts.Clock.Now()
	decided := false
	err = ws.DB.InTx(r.Context(), func(tx *store.Tx) error {
		locked, err := tx.LockOAuthRequest(r.Context(), req.ID)
		if err != nil || locked.DecidedAt != nil || !locked.ExpiresAt.After(now) {
			return err
		}
		decided = true
		return tx.ApproveOAuthRequest(r.Context(), req.ID, store.OAuthGrant{ID: a.opts.IDs.NewID().String(), Client: req.Client,
			ActorID: agentID, OnBehalfOfID: p.Actor.ID, Scopes: scopes, Resource: req.Resource, CreatedAt: now},
			auth.HashSecret(code), now.Add(oauthCodeValidity))
	})
	if err != nil {
		a.internalError(w, r, "approve authorization request", err)
		return
	}
	if !decided {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "oauth.request_not_found")
		return
	}
	params := url.Values{"code": {code}, "iss": {issuer(r)}}
	if req.State != nil {
		params.Set("state", *req.State)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, redirectJSON{withParams(req.RedirectURI, params)})
}

// ownsActiveAgent reports whether agentID is an active agent the person
// owns.
func (a *API) ownsActiveAgent(ctx context.Context, ws Workspace, p Principal, agentID string) (bool, error) {
	if !isUUID(agentID) {
		return false, nil
	}
	actor, err := ws.DB.GetActor(ctx, agentID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if actor.Kind != "agent" || actor.Status != "active" {
		return false, nil
	}
	agent, err := ws.DB.GetAgent(ctx, agentID)
	if err != nil {
		return false, err
	}
	return agent.OwnerActorID == p.Actor.ID && agent.Builtin == nil, nil
}

// createConsentAgent creates an agent owned by the person, with autonomy
// propose and the approved scopes, through createAgent.
func (a *API) createConsentAgent(w http.ResponseWriter, r *http.Request, p Principal, ws Workspace, agentID, name string, scopes []string) (string, bool) {
	if agentID == "" {
		agentID = a.opts.IDs.NewID().String()
	}
	catalog, err := spec.Mutations()
	if err != nil {
		a.internalError(w, r, "load mutation catalogue", err)
		return "", false
	}
	args, err := json.Marshal(map[string]any{"agent_id": agentID, "display_name": name, "autonomy_level": "propose", "granted_scopes": scopes})
	if err != nil {
		a.internalError(w, r, "create agent", err)
		return "", false
	}
	ex := a.executor(ws, catalog)
	res, err := ex.Submit(r.Context(), mutate.Caller{Actor: p.Actor, Viewer: p.Viewer(a.opts.Clock.Now())},
		// A fresh id from the system clock, as the MCP server makes them,
		// so the mutation is never mistaken for a replayed one.
		mutate.Request{Name: "createAgent", Version: 1, ClientMutationID: uuid.Must(uuid.NewV7()).String(), Args: args})
	if err != nil {
		a.internalError(w, r, "create agent", err)
		return "", false
	}
	if res.Status != "applied" {
		status, key := res.HTTPStatus, res.ReasonKey
		if status != http.StatusForbidden {
			status, key = http.StatusUnprocessableEntity, "oauth.agent_invalid"
		}
		writeProblemDetail(w, r, a.opts.Messages, status, key, "/new_agent")
		return "", false
	}
	a.streams.notify(ws.ID)
	return agentID, true
}

// denyOAuthRequest is POST /v1/oauth/requests/{requestId}/deny.
func (a *API) denyOAuthRequest(w http.ResponseWriter, r *http.Request) {
	p, req, _, ok := a.pendingOAuthRequest(w, r)
	if !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	now := a.opts.Clock.Now()
	decided := false
	err := ws.DB.InTx(r.Context(), func(tx *store.Tx) error {
		locked, err := tx.LockOAuthRequest(r.Context(), req.ID)
		if err != nil || locked.DecidedAt != nil || !locked.ExpiresAt.After(now) {
			return err
		}
		decided = true
		return tx.DenyOAuthRequest(r.Context(), req.ID, p.Actor.ID, now)
	})
	if err != nil {
		a.internalError(w, r, "deny authorization request", err)
		return
	}
	if !decided {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "oauth.request_not_found")
		return
	}
	params := url.Values{"error": {"access_denied"}, "iss": {issuer(r)}}
	if req.State != nil {
		params.Set("state", *req.State)
	}
	writeJSON(w, http.StatusOK, redirectJSON{withParams(req.RedirectURI, params)})
}
