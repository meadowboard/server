package api

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/mutate"
	"github.com/meadowboard/server/internal/store"
)

// Principal is who a request acts as.
type Principal struct {
	Actor        store.Actor
	OnBehalfOfID string // the actor this request acts for; Actor.ID when acting for itself
	Role         string // the workspace role it acts with; see specs/permissions.md
	Scopes       []string
	AllScopes    bool   // sessions have every scope
	SessionID    string // set when signed in with the mb_session cookie
	// SignedInAt is when the session signed in; zero without a session.
	SignedInAt time.Time
	// ToolCaller is the actor that called an app's tool, when the app acts
	// for it with the call's access token; nil otherwise.
	ToolCaller *store.Actor
}

// Has reports whether the principal was granted scope.
func (p Principal) Has(scope string) bool { return p.AllScopes || slices.Contains(p.Scopes, scope) }

// Viewer returns the store viewer that reads for this principal use.
func (p Principal) Viewer(now time.Time) store.Viewer {
	v := store.Viewer{ActorID: p.Actor.ID, PrincipalID: p.OnBehalfOfID, Role: p.Role, Scopes: p.Scopes, AllScopes: p.AllScopes, Now: now}
	if p.ToolCaller != nil {
		v.ToolCallerID = p.ToolCaller.ID
	}
	return v
}

// mutateCaller returns the caller that submits this principal's mutations.
func (p Principal) mutateCaller(now time.Time) mutate.Caller {
	c := mutate.Caller{Actor: p.Actor, Viewer: p.Viewer(now)}
	if p.ToolCaller != nil && p.ToolCaller.Kind == "agent" {
		c.ToolAgentID = p.ToolCaller.ID
	}
	return c
}

// requireScope writes a 403 problem and returns false when the request's
// principal lacks scope.
func (a *API) requireScope(w http.ResponseWriter, r *http.Request, scope string) (Principal, bool) {
	p, _ := PrincipalFrom(r.Context())
	if !p.Has(scope) {
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "permission.scope_missing")
		return p, false
	}
	return p, true
}

// requireAnyScope is requireScope for operations that need one of several
// scopes.
func (a *API) requireAnyScope(w http.ResponseWriter, r *http.Request, scopes ...string) (Principal, bool) {
	p, _ := PrincipalFrom(r.Context())
	for _, s := range scopes {
		if p.Has(s) {
			return p, true
		}
	}
	writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "permission.scope_missing")
	return p, false
}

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
		if errors.Is(err, errUnauthenticated) && r.Header.Get("Authorization") == "" {
			if p, err = a.principalFromSession(r); err == nil && !sameOrigin(r) {
				writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "problem.forbidden")
				return
			}
		}
		if err != nil {
			if !errors.Is(err, errUnauthenticated) {
				a.opts.Log.ErrorContext(r.Context(), "authenticate", "err", err)
				writeProblem(w, r, a.opts.Messages, http.StatusInternalServerError, "problem.internal")
				return
			}
			if !a.limits.allow(w, r, a.opts.Messages, "ip:"+a.clientIP(r), a.limits.requests) {
				return
			}
			w.Header().Set("WWW-Authenticate", bearerChallenge(r, "v1"))
			writeProblem(w, r, a.opts.Messages, http.StatusUnauthorized, "problem.unauthorized")
			return
		}
		// What an authenticated response holds depends on the caller's
		// permissions, so no cache may keep it.
		w.Header().Set("Cache-Control", "no-store")
		if p.ToolCaller != nil && !callTokenAllows(r) {
			writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "permission.denied")
			return
		}
		ws, _ := WorkspaceFrom(r.Context())
		if !a.limits.allow(w, r, a.opts.Messages, ws.ID+"/"+p.Actor.ID, a.limits.forRequest(r, p)...) {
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
	if strings.HasPrefix(token, callTokenPrefix) {
		return a.principalFromCallToken(r.Context(), ws, token)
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
	principal := g.Actor
	if g.OnBehalfOfID != "" && g.OnBehalfOfID != g.Actor.ID {
		principal, err = ws.DB.GetActor(r.Context(), g.OnBehalfOfID)
		if err != nil {
			return Principal{}, err
		}
		if principal.Status != "active" {
			return Principal{}, errUnauthenticated
		}
	}
	role, err := a.roleOf(r.Context(), ws, principal)
	if err != nil {
		return Principal{}, err
	}
	return Principal{Actor: g.Actor, OnBehalfOfID: principal.ID, Role: role, Scopes: g.Scopes}, nil
}

// roleOf returns the workspace role a principal acts with. Humans have
// their membership's role; agents and apps acting for themselves act as
// members. A human who is no longer a member can't use the workspace.
func (a *API) roleOf(ctx context.Context, ws Workspace, principal store.Actor) (string, error) {
	if principal.Kind != "human" {
		return "member", nil
	}
	role, err := a.opts.Directory.GetMemberRole(ctx, ws.ID, principal.AccountID)
	if errors.Is(err, store.ErrNotFound) {
		return "", errUnauthenticated
	}
	return role, err
}
