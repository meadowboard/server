package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/meadowboard/server/internal/auth"
	"github.com/meadowboard/server/internal/store"
)

// oauthError is an RFC 6749 section 5.2 error response. OAuth clients
// expect this shape rather than a problem document.
type oauthError struct {
	Error string `json:"error"`
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
	RefreshToken string `json:"refresh_token,omitempty"`
}

const maxTokenRequestBytes = 16 << 10

// isMemberOf reports whether an account is a member of the workspace.
func (a *API) isMemberOf(ws Workspace) auth.IsMember {
	return func(ctx context.Context, accountID string) (bool, error) {
		_, err := a.opts.Directory.GetMemberRole(ctx, ws.ID, accountID)
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		return err == nil, err
	}
}

// authenticateGrantClient checks the client of an authorization_code or
// refresh_token request: an installed app must authenticate with its
// secret, and every other client is public and must send none.
func (a *API) authenticateGrantClient(ctx context.Context, ws Workspace, id, secret string, withSecret bool) (bool, error) {
	if _, err := uuid.Parse(id); err != nil {
		return !withSecret, nil
	}
	c, err := ws.DB.GetOAuthClient(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return !withSecret, nil // the grant itself is then refused
	}
	if err != nil {
		return false, err
	}
	if c.Kind != "app" {
		return !withSecret, nil
	}
	return withSecret && !c.Revoked && subtle.ConstantTimeCompare(c.SecretHash, auth.HashSecret(secret)) == 1, nil
}

// postToken is the OAuth 2.1 token endpoint. It supports the client
// credentials grant for agents and apps, where the client authenticates
// with HTTP Basic or with client_id and client_secret in the form, never
// both, and the authorization code and refresh token grants for public
// clients and installed apps.
func (a *API) postToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, maxTokenRequestBytes)
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") || r.ParseForm() != nil {
		writeJSON(w, http.StatusBadRequest, oauthError{"invalid_request"})
		return
	}
	form := r.PostForm
	for _, k := range []string{"grant_type", "client_id", "client_secret", "scope", "code", "redirect_uri", "code_verifier", "resource", "refresh_token"} {
		if len(form[k]) > 1 {
			writeJSON(w, http.StatusBadRequest, oauthError{"invalid_request"})
			return
		}
	}
	id, secret, basic := r.BasicAuth()
	if basic && (form.Has("client_id") || form.Has("client_secret")) {
		writeJSON(w, http.StatusBadRequest, oauthError{"invalid_request"})
		return
	}
	if !basic {
		id, secret = form.Get("client_id"), form.Get("client_secret")
	}
	ws, _ := WorkspaceFrom(r.Context())
	isMember := a.isMemberOf(ws)
	switch form.Get("grant_type") {
	case "client_credentials":
	case "authorization_code", "refresh_token":
		if ok, err := a.authenticateGrantClient(r.Context(), ws, id, secret, basic || form.Has("client_secret")); err != nil {
			a.internalError(w, r, "token grant", err)
			return
		} else if !ok {
			if basic {
				w.Header().Set("WWW-Authenticate", `Basic realm="meadowboard"`)
			}
			writeJSON(w, http.StatusUnauthorized, oauthError{"invalid_client"})
			return
		}
		a.grantTokens(w, r, ws, id, form)
		return
	case "":
		writeJSON(w, http.StatusBadRequest, oauthError{"invalid_request"})
		return
	default:
		writeJSON(w, http.StatusBadRequest, oauthError{"unsupported_grant_type"})
		return
	}
	tok, err := auth.ClientCredentials(r.Context(), ws.DB, a.opts.Clock, a.opts.IDs, isMember, id, secret, strings.Fields(form.Get("scope")))
	switch {
	case errors.Is(err, auth.ErrInvalidClient):
		if basic {
			w.Header().Set("WWW-Authenticate", `Basic realm="meadowboard"`)
		}
		writeJSON(w, http.StatusUnauthorized, oauthError{"invalid_client"})
		return
	case errors.Is(err, auth.ErrUnauthorizedClient):
		writeJSON(w, http.StatusBadRequest, oauthError{"unauthorized_client"})
		return
	case errors.Is(err, auth.ErrInvalidScope):
		writeJSON(w, http.StatusBadRequest, oauthError{"invalid_scope"})
		return
	case err != nil:
		a.opts.Log.ErrorContext(r.Context(), "client credentials grant", "err", err)
		writeProblem(w, r, a.opts.Messages, http.StatusInternalServerError, "problem.internal")
		return
	}
	writeJSON(w, http.StatusOK, tokenResponse{
		AccessToken: tok.Token,
		TokenType:   "Bearer",
		ExpiresIn:   int(auth.AccessTokenTTL.Seconds()),
		Scope:       strings.Join(tok.Scopes, " "),
	})
}
