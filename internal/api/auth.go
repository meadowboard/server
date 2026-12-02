package api

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/meadowboard/server/internal/store"
)

// Principal is who a request acts as.
type Principal struct {
	Actor        store.Actor
	OnBehalfOfID string // the actor this request acts for; Actor.ID when acting for itself
	Scopes       []string
}

// Has reports whether the principal was granted scope.
func (p Principal) Has(scope string) bool { return slices.Contains(p.Scopes, scope) }

type principalKey struct{}

// PrincipalFrom returns the authenticated principal of a request.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// HandleAuthenticated registers an endpoint that needs an authenticated
// principal. Requests without valid credentials get 401.
func (a *API) HandleAuthenticated(pattern string, h http.Handler) {
	a.mux.Handle(pattern, a.authenticate(h))
}

func (a *API) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := a.principalFromBearer(r)
		if err != nil {
			if !errors.Is(err, errUnauthenticated) {
				a.opts.Log.ErrorContext(r.Context(), "authenticate", "err", err)
				writeProblem(w, r, a.opts.Messages, http.StatusInternalServerError, "problem.internal")
				return
			}
			w.Header().Set("WWW-Authenticate", `Bearer realm="meadowboard"`)
			writeProblem(w, r, a.opts.Messages, http.StatusUnauthorized, "problem.unauthorized")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	})
}

var errUnauthenticated = errors.New("api: unauthenticated")

// principalFromBearer authenticates an OAuth access token. Expired,
// revoked and unknown tokens, and tokens of disabled actors, are all
// rejected the same way, so a caller can't tell them apart.
func (a *API) principalFromBearer(r *http.Request) (Principal, error) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return Principal{}, errUnauthenticated
	}
	ws, ok := WorkspaceFrom(r.Context())
	if !ok {
		return Principal{}, errors.New("api: no workspace in request context")
	}
	hash := sha256.Sum256([]byte(token))
	g, err := ws.DB.GetTokenByHash(r.Context(), hash[:])
	if errors.Is(err, store.ErrNotFound) {
		return Principal{}, errUnauthenticated
	}
	if err != nil {
		return Principal{}, err
	}
	if g.Revoked || !a.opts.Clock.Now().Before(g.ExpiresAt) || g.Actor.Status != "active" {
		return Principal{}, errUnauthenticated
	}
	onBehalfOf := g.OnBehalfOfID
	if onBehalfOf == "" {
		onBehalfOf = g.Actor.ID
	}
	return Principal{Actor: g.Actor, OnBehalfOfID: onBehalfOf, Scopes: g.Scopes}, nil
}
