package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/meadowboard/server/internal/auth"
	"github.com/meadowboard/server/internal/store"
)

// oauthError is an RFC 6749 section 5.2 error response. OAuth clients
// expect this shape rather than a problem document.
type oauthError struct {
	Error string `json:"error"`
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
	Scope       string `json:"scope"`
}

const maxTokenRequestBytes = 16 << 10

// postToken is the OAuth 2.1 token endpoint. It supports the client
// credentials grant for agents; the client authenticates with HTTP Basic
// or with client_id and client_secret in the form, never both.
func (a *API) postToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, maxTokenRequestBytes)
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") || r.ParseForm() != nil {
		writeJSON(w, http.StatusBadRequest, oauthError{"invalid_request"})
		return
	}
	form := r.PostForm
	for _, k := range []string{"grant_type", "client_id", "client_secret", "scope"} {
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
	if form.Get("grant_type") != "client_credentials" {
		code := "unsupported_grant_type"
		if !form.Has("grant_type") {
			code = "invalid_request"
		}
		writeJSON(w, http.StatusBadRequest, oauthError{code})
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	isMember := func(ctx context.Context, accountID string) (bool, error) {
		_, err := a.opts.Directory.GetMemberRole(ctx, ws.ID, accountID)
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		return err == nil, err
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
