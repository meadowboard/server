package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/store"
)

// callTokenPrefix starts the access token an app gets with a call of a tool
// that acts for the caller (specs/app-manifest.md, Acting for the caller).
const callTokenPrefix = "mbc_"

// callToken is what a call token holds. The token is this, encrypted and
// authenticated with the server's secret key, so nothing is stored for a
// call and no other party can read or make one.
type callToken struct {
	AppID       string    `json:"app"`
	CallerID    string    `json:"caller"`
	PrincipalID string    `json:"principal"`
	Scopes      []string  `json:"scopes"`
	ExpiresAt   time.Time `json:"exp"`
}

// callTokenPurpose binds call tokens to a workspace and keeps other sealed
// secrets from being used as one.
func callTokenPurpose(workspaceID string) string { return workspaceID + "/app_call_token" }

// issueCallToken returns a token with which the app acts for the caller
// until the server stops waiting for the call's answer.
func (a *API) issueCallToken(ws Workspace, app store.AppRecord, caller Principal, now time.Time) (string, error) {
	if a.opts.SecretKey == nil {
		return "", errors.New("api: no secret key")
	}
	raw, err := json.Marshal(callToken{AppID: app.ActorID, CallerID: caller.Actor.ID, PrincipalID: caller.OnBehalfOfID,
		Scopes: app.GrantedScopes, ExpiresAt: now.Add(appToolTimeout)})
	if err != nil {
		return "", err
	}
	return callTokenPrefix + a.opts.SecretKey.Seal(string(raw), callTokenPurpose(ws.ID)), nil
}

// principalFromCallToken authenticates a call token: the app is the actor,
// acting for the caller's principal. Everything the token relies on is
// checked again, so uninstalling the app, taking a scope from it or
// disabling the caller works at once.
func (a *API) principalFromCallToken(ctx context.Context, ws Workspace, token string) (Principal, error) {
	if a.opts.SecretKey == nil {
		return Principal{}, errUnauthenticated
	}
	raw, err := a.opts.SecretKey.Open(strings.TrimPrefix(token, callTokenPrefix), callTokenPurpose(ws.ID))
	if err != nil {
		return Principal{}, errUnauthenticated
	}
	var t callToken
	if json.Unmarshal([]byte(raw), &t) != nil || !a.opts.Clock.Now().Before(t.ExpiresAt) {
		return Principal{}, errUnauthenticated
	}
	app, err := ws.DB.GetInstalledApp(ctx, t.AppID)
	if errors.Is(err, store.ErrNotFound) {
		return Principal{}, errUnauthenticated
	} else if err != nil {
		return Principal{}, err
	}
	var actors [3]store.Actor
	for i, id := range []string{t.AppID, t.CallerID, t.PrincipalID} {
		actors[i], err = ws.DB.GetActor(ctx, id)
		if errors.Is(err, store.ErrNotFound) || (err == nil && actors[i].Status != "active") {
			return Principal{}, errUnauthenticated
		} else if err != nil {
			return Principal{}, err
		}
	}
	role, err := a.roleOf(ctx, ws, actors[2])
	if err != nil {
		return Principal{}, err
	}
	scopes := slices.DeleteFunc(t.Scopes, func(s string) bool { return !slices.Contains(app.GrantedScopes, s) })
	if scopes == nil {
		scopes = []string{}
	}
	return Principal{Actor: actors[0], OnBehalfOfID: t.PrincipalID, Role: role, Scopes: scopes, ToolCaller: &actors[1]}, nil
}

// callTokenAllows reports whether a call token may be used for a request:
// reads and mutations that finish within the call, nothing that goes on
// after it, such as a sync stream or an export.
func callTokenAllows(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet:
		return !strings.HasPrefix(r.URL.Path, "/v1/sync/") && !strings.HasPrefix(r.URL.Path, "/v1/exports")
	case http.MethodPost:
		return slices.Contains([]string{"/v1/mutations", "/v1/search/similar", "/v1/items/query"}, r.URL.Path)
	}
	return false
}
