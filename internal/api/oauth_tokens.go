package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/auth"
	"github.com/meadowboard/server/internal/clientmeta"
)

func (a *API) grants(ws Workspace) auth.Grants {
	return auth.Grants{DB: ws.DB, Clock: a.opts.Clock, IDs: a.opts.IDs, IsMember: a.isMemberOf(ws)}
}

// grantTokens answers the authorization_code and refresh_token grants of
// the token endpoint (specs/auth.md, Authorization code with PKCE).
// clientID is the authenticated client, from the form or HTTP Basic.
func (a *API) grantTokens(w http.ResponseWriter, r *http.Request, ws Workspace, clientID string, form url.Values) {
	if clientID == "" {
		writeJSON(w, http.StatusBadRequest, oauthError{"invalid_request"})
		return
	}
	g := a.grants(ws)
	var tok auth.GrantTokens
	var err error
	if form.Get("grant_type") == "authorization_code" {
		for _, k := range []string{"code", "redirect_uri", "code_verifier", "resource"} {
			if form.Get(k) == "" {
				writeJSON(w, http.StatusBadRequest, oauthError{"invalid_request"})
				return
			}
		}
		tok, err = g.ExchangeCode(r.Context(), auth.CodeExchange{Code: form.Get("code"), ClientID: clientID, RedirectURI: form.Get("redirect_uri"),
			CodeVerifier: form.Get("code_verifier"), Resource: form.Get("resource")})
	} else {
		if form.Get("refresh_token") == "" {
			writeJSON(w, http.StatusBadRequest, oauthError{"invalid_request"})
			return
		}
		tok, err = g.Refresh(r.Context(), form.Get("refresh_token"), clientID, form.Get("resource"))
	}
	switch {
	case errors.Is(err, auth.ErrInvalidGrant):
		writeJSON(w, http.StatusBadRequest, oauthError{"invalid_grant"})
		return
	case errors.Is(err, auth.ErrInvalidScope):
		writeJSON(w, http.StatusBadRequest, oauthError{"invalid_scope"})
		return
	case err != nil:
		a.internalError(w, r, "token grant", err)
		return
	}
	writeJSON(w, http.StatusOK, tokenResponse{AccessToken: tok.Token, TokenType: "Bearer", ExpiresIn: int(auth.AccessTokenTTL.Seconds()),
		Scope: strings.Join(tok.Scopes, " "), RefreshToken: tok.RefreshToken})
}

// revokeToken is POST /oauth/revoke (RFC 7009). It answers 200 whether or
// not the token existed, so it can't be used to probe tokens.
func (a *API) revokeToken(w http.ResponseWriter, r *http.Request) {
	if !a.limits.allow(w, r, a.opts.Messages, "ip:"+a.clientIP(r), a.limits.requests) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, maxTokenRequestBytes)
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") || r.ParseForm() != nil ||
		r.PostForm.Get("token") == "" || r.PostForm.Get("client_id") == "" {
		writeJSON(w, http.StatusBadRequest, oauthError{"invalid_request"})
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	if err := a.grants(ws).Revoke(r.Context(), r.PostForm.Get("token"), r.PostForm.Get("client_id")); err != nil {
		a.internalError(w, r, "revoke token", err)
		return
	}
	a.streams.notify(ws.ID)
	w.WriteHeader(http.StatusOK)
}

type oauthGrantJSON struct {
	ID         string                 `json:"id"`
	Client     oauthClientSummaryJSON `json:"client"`
	ActorID    string                 `json:"actor_id"`
	Scopes     []string               `json:"scopes"`
	CreatedAt  time.Time              `json:"created_at"`
	LastUsedAt *time.Time             `json:"last_used_at"`
}

// listConnections is GET /v1/me/connections.
func (a *API) listConnections(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	if p.SessionID == "" {
		writeProblem(w, r, a.opts.Messages, http.StatusUnauthorized, "problem.unauthorized")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	grants, err := ws.DB.ListOAuthGrants(r.Context(), p.Actor.ID)
	if err != nil {
		a.internalError(w, r, "list connections", err)
		return
	}
	out := struct {
		Connections []oauthGrantJSON `json:"connections"`
	}{Connections: []oauthGrantJSON{}}
	for _, g := range grants {
		client := authorizeClient{ID: g.Client, Kind: "registered"}
		if clientmeta.IsClientIDURL(g.Client) {
			// A document that can't be fetched now still names its host.
			client.Kind = "metadata_document"
		}
		if c, ok, err := a.lookupAuthorizeClient(r.Context(), ws, g.Client); err != nil {
			a.internalError(w, r, "list connections", err)
			return
		} else if ok {
			client = c
		}
		summary := client.summary()
		j := oauthGrantJSON{ID: g.ID, Client: summary, ActorID: g.ActorID, Scopes: g.Scopes, CreatedAt: g.CreatedAt.UTC(), LastUsedAt: g.LastUsedAt}
		if j.LastUsedAt != nil {
			t := j.LastUsedAt.UTC()
			j.LastUsedAt = &t
		}
		out.Connections = append(out.Connections, j)
	}
	writeJSON(w, http.StatusOK, out)
}

// revokeConnection is DELETE /v1/me/connections/{grantId}.
func (a *API) revokeConnection(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	if p.SessionID == "" {
		writeProblem(w, r, a.opts.Messages, http.StatusUnauthorized, "problem.unauthorized")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	err := a.grants(ws).RevokeConnection(r.Context(), p.Actor.ID, r.PathValue("grantId"))
	if errors.Is(err, auth.ErrGrantNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "oauth.connection_not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "revoke connection", err)
		return
	}
	a.streams.notify(ws.ID)
	w.WriteHeader(http.StatusNoContent)
}

// authorizationServerMetadata is GET /.well-known/oauth-authorization-server
// (RFC 8414).
func (a *API) authorizationServerMetadata(w http.ResponseWriter, r *http.Request) {
	iss := issuer(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         iss,
		"authorization_endpoint":                         iss + "/oauth/authorize",
		"token_endpoint":                                 iss + "/oauth/token",
		"revocation_endpoint":                            iss + "/oauth/revoke",
		"registration_endpoint":                          iss + "/oauth/register",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token", "client_credentials"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none", "client_secret_basic", "client_secret_post"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"scopes_supported":                               auth.Scopes,
		"authorization_response_iss_parameter_supported": true,
		"client_id_metadata_document_supported":          true,
	})
}

// protectedResourceMetadata is GET /.well-known/oauth-protected-resource/v1
// and .../mcp (RFC 9728).
func (a *API) protectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	if res := r.PathValue("resource"); res != "v1" && res != "mcp" {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "problem.not_found")
		return
	}
	iss := issuer(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 iss + "/" + r.PathValue("resource"),
		"authorization_servers":    []string{iss},
		"scopes_supported":         auth.Scopes,
		"bearer_methods_supported": []string{"header"},
	})
}

// bearerChallenge is the WWW-Authenticate value of a 401 from a resource,
// pointing clients at its metadata (specs/auth.md, Discovery).
func bearerChallenge(r *http.Request, resource string) string {
	return `Bearer realm="meadowboard", resource_metadata="` + issuer(r) + `/.well-known/oauth-protected-resource/` + resource + `"`
}
