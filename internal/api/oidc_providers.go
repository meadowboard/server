package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/meadowboard/server/internal/secrets"
	"github.com/meadowboard/server/internal/store"
)

// A workspace's own OIDC providers (specs/auth.md, Workspace providers).
const maxWorkspaceOIDCProviders = 20

type oidcProviderAdminJSON struct {
	ID              string    `json:"id"`
	Source          string    `json:"source"`
	Name            string    `json:"name"`
	Issuer          string    `json:"issuer"`
	ClientID        string    `json:"client_id"`
	HasClientSecret bool      `json:"has_client_secret"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func fromStoredOIDCProvider(p store.StoredOIDCProvider) oidcProviderAdminJSON {
	out := oidcProviderAdminJSON{ID: p.ID, Source: "workspace", Name: p.Name, Issuer: p.Issuer, ClientID: p.ClientID,
		HasClientSecret: p.SecretRef != store.OIDCSecretNone && p.SecretRef != store.OIDCSecretInConfig,
		CreatedAt:       p.CreatedAt.UTC(), UpdatedAt: p.UpdatedAt.UTC()}
	if p.WorkspaceID == nil {
		out.Source, out.HasClientSecret = "deployment", false
	}
	return out
}

// oidcSecretPurpose binds a sealed client secret to its workspace and
// provider.
func oidcSecretPurpose(workspaceID, providerID string) string {
	return "oidc-client-secret:" + workspaceID + ":" + providerID
}

// workspaceOIDCProviders returns the providers people can use on the
// workspace, sorted by name: the configured deployment ones and the
// workspace's own. Deployment providers left in the control plane after
// being removed from MB_OIDC_PROVIDERS are not listed.
func (a *API) workspaceOIDCProviders(r *http.Request, ws Workspace) ([]store.StoredOIDCProvider, error) {
	stored, err := a.opts.Accounts.ListOIDCProviders(r.Context(), ws.ID)
	if err != nil {
		return nil, err
	}
	out := make([]store.StoredOIDCProvider, 0, len(a.opts.OIDCProviders)+len(stored))
	for _, c := range a.opts.OIDCProviders {
		p := store.StoredOIDCProvider{OIDCProvider: store.OIDCProvider{ID: c.ID, Name: c.Name, Issuer: c.Issuer, ClientID: c.ClientID},
			SecretRef: store.OIDCSecretInConfig}
		if i := slices.IndexFunc(stored, func(s store.StoredOIDCProvider) bool { return s.ID == c.ID }); i >= 0 {
			p.CreatedAt, p.UpdatedAt = stored[i].CreatedAt, stored[i].UpdatedAt
		}
		out = append(out, p)
	}
	for _, p := range stored {
		if p.WorkspaceID != nil && *p.WorkspaceID == ws.ID {
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(x, y store.StoredOIDCProvider) int {
		return cmp.Or(cmp.Compare(x.Name, y.Name), cmp.Compare(x.ID, y.ID))
	})
	return out, nil
}

// listWorkspaceOidcProviders is GET /v1/oidc-providers.
func (a *API) listWorkspaceOidcProviders(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireSessionAdmin(w, r); !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	list, err := a.workspaceOIDCProviders(r, ws)
	if err != nil {
		a.internalError(w, r, "list oidc providers", err)
		return
	}
	out := make([]oidcProviderAdminJSON, 0, len(list))
	for _, p := range list {
		out = append(out, fromStoredOIDCProvider(p))
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": out, "redirect_uri": issuer(r) + oidcCallbackPath})
}

// oidcProviderInput is the body of POST and PUT /v1/oidc-providers.
type oidcProviderInput struct {
	Name         string          `json:"name"`
	Issuer       string          `json:"issuer"`
	ClientID     string          `json:"client_id"`
	ClientSecret json.RawMessage `json:"client_secret"` // absent, null or a string
}

// readOIDCProviderInput validates the body. secret is nil when none was
// given, and set says whether client_secret was present at all.
func (a *API) readOIDCProviderInput(w http.ResponseWriter, r *http.Request) (in oidcProviderInput, secret *string, set, ok bool) {
	if !a.decodeJSONBody(w, r, &in, false) {
		return in, nil, false, false
	}
	set = len(in.ClientSecret) > 0
	if set && string(in.ClientSecret) != "null" {
		if err := json.Unmarshal(in.ClientSecret, &secret); err != nil || *secret == "" || len(*secret) > 4096 {
			writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/client_secret")
			return in, nil, set, false
		}
	}
	in.Name = strings.TrimSpace(in.Name)
	u, err := url.Parse(in.Issuer)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 100 || !validText(in.Name):
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/name")
		return in, nil, set, false
	case err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || len(in.Issuer) > 2048 ||
		(u.Scheme != "https" && u.Scheme != "http"):
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/issuer")
		return in, nil, set, false
	case in.ClientID == "" || len(in.ClientID) > 500 || !validText(in.ClientID):
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/client_id")
		return in, nil, set, false
	case u.Scheme == "http" && !a.opts.OIDCAllowHTTP:
		writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "oidc_provider.issuer_not_allowed")
		return in, nil, set, false
	case slices.ContainsFunc(a.opts.OIDCProviders, func(c OIDCProvider) bool { return c.Issuer == in.Issuer }):
		writeProblem(w, r, a.opts.Messages, http.StatusConflict, "oidc_provider.issuer_taken")
		return in, nil, set, false
	case secret != nil && a.opts.SecretKey == nil:
		writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "oidc_provider.secret_key_missing")
		return in, nil, set, false
	}
	return in, secret, set, true
}

// discoverOIDCIssuer reads the issuer's discovery document, which must
// name the same issuer, and answers 422 when it can't.
func (a *API) discoverOIDCIssuer(w http.ResponseWriter, r *http.Request, issuerURL string) bool {
	if _, err := oidc.NewProvider(a.oidcContext(r.Context(), true), issuerURL); err != nil {
		if r.Context().Err() == nil {
			a.opts.Log.InfoContext(r.Context(), "oidc provider discovery failed", "issuer", issuerURL, "err", err)
			writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "oidc_provider.unreachable")
		}
		return false
	}
	return true
}

func (a *API) oidcProviderChange(p Principal, secretChanged bool) store.OIDCProviderChange {
	c := store.OIDCProviderChange{AuditID: a.opts.IDs.NewID().String(), ActorID: p.Actor.ID, SecretChanged: secretChanged, At: a.opts.Clock.Now()}
	if p.OnBehalfOfID != "" {
		c.OnBehalfOfID = &p.OnBehalfOfID
	}
	return c
}

// writeOIDCProviderSaveError answers a failed save.
func (a *API) writeOIDCProviderSaveError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrDuplicate):
		writeProblem(w, r, a.opts.Messages, http.StatusConflict, "oidc_provider.issuer_taken")
	case errors.Is(err, store.ErrLimitReached):
		writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "oidc_provider.limit_reached")
	case errors.Is(err, store.ErrNotFound):
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "oidc_provider.not_found")
	default:
		a.internalError(w, r, "save oidc provider", err)
	}
}

// createOidcProvider is POST /v1/oidc-providers.
func (a *API) createOidcProvider(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireSessionAdmin(w, r)
	if !ok {
		return
	}
	in, secret, _, ok := a.readOIDCProviderInput(w, r)
	if !ok || !a.discoverOIDCIssuer(w, r, in.Issuer) {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	id := a.opts.IDs.NewID().String()
	ref := store.OIDCSecretNone
	if secret != nil {
		ref = a.opts.SecretKey.Seal(*secret, oidcSecretPurpose(ws.ID, id))
	}
	saved, err := a.opts.Accounts.AddWorkspaceOIDCProvider(r.Context(), store.StoredOIDCProvider{
		OIDCProvider: store.OIDCProvider{ID: id, Name: in.Name, Issuer: in.Issuer, ClientID: in.ClientID},
		WorkspaceID:  &ws.ID, SecretRef: ref}, maxWorkspaceOIDCProviders, a.oidcProviderChange(p, secret != nil))
	if err != nil {
		a.writeOIDCProviderSaveError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, fromStoredOIDCProvider(saved))
}

// workspaceOIDCProvider returns the workspace's own provider named by the
// path, or answers 404.
func (a *API) workspaceOIDCProvider(w http.ResponseWriter, r *http.Request, ws Workspace) (store.StoredOIDCProvider, bool) {
	id := r.PathValue("providerId")
	if isUUID(id) {
		old, err := a.opts.Accounts.GetOIDCProvider(r.Context(), id)
		if err == nil && old.WorkspaceID != nil && *old.WorkspaceID == ws.ID {
			return old, true
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			a.internalError(w, r, "read oidc provider", err)
			return store.StoredOIDCProvider{}, false
		}
	}
	writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "oidc_provider.not_found")
	return store.StoredOIDCProvider{}, false
}

// updateOidcProvider is PUT /v1/oidc-providers/{providerId}.
func (a *API) updateOidcProvider(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireSessionAdmin(w, r)
	if !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	old, ok := a.workspaceOIDCProvider(w, r, ws)
	if !ok {
		return
	}
	in, secret, set, ok := a.readOIDCProviderInput(w, r)
	if !ok {
		return
	}
	// The secret to store: a new one, the stored one while the issuer is
	// unchanged and none was given, or none.
	ref := store.OIDCSecretNone
	switch {
	case secret != nil:
		ref = a.opts.SecretKey.Seal(*secret, oidcSecretPurpose(ws.ID, old.ID))
	case !set && old.SecretRef != store.OIDCSecretNone && old.Issuer == in.Issuer:
		var err error
		if a.opts.SecretKey != nil {
			_, err = a.opts.SecretKey.Open(old.SecretRef, oidcSecretPurpose(ws.ID, old.ID))
		}
		if a.opts.SecretKey == nil || errors.Is(err, secrets.ErrUndecryptable) {
			writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "oidc_provider.client_secret_unreadable")
			return
		}
		if err != nil {
			a.internalError(w, r, "read oidc client secret", err)
			return
		}
		ref = old.SecretRef
	}
	if !a.discoverOIDCIssuer(w, r, in.Issuer) {
		return
	}
	saved, err := a.opts.Accounts.UpdateWorkspaceOIDCProvider(r.Context(), store.StoredOIDCProvider{
		OIDCProvider: store.OIDCProvider{ID: old.ID, Name: in.Name, Issuer: in.Issuer, ClientID: in.ClientID},
		WorkspaceID:  &ws.ID, SecretRef: ref}, a.oidcProviderChange(p, ref != old.SecretRef))
	if err != nil {
		a.writeOIDCProviderSaveError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, fromStoredOIDCProvider(saved))
}

// removeOidcProvider is DELETE /v1/oidc-providers/{providerId}.
func (a *API) removeOidcProvider(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireSessionAdmin(w, r)
	if !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	old, ok := a.workspaceOIDCProvider(w, r, ws)
	if !ok {
		return
	}
	if err := a.opts.Accounts.RemoveWorkspaceOIDCProvider(r.Context(), ws.ID, old.ID, a.oidcProviderChange(p, old.SecretRef != store.OIDCSecretNone)); err != nil {
		a.writeOIDCProviderSaveError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
