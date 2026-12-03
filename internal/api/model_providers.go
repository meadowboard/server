package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/models"
	"github.com/meadowboard/server/internal/secrets"
	"github.com/meadowboard/server/internal/store"
)

// ModelProviderPolicy is the operator's limits on model providers
// (MB_MODEL_PROVIDER_ALLOW_HTTP and MB_MODEL_PROVIDER_ALLOWED_HOSTS).
type ModelProviderPolicy struct {
	AllowHTTP bool
	// AllowedHosts, when not empty, are the only hosts providers may use.
	AllowedHosts []string
}

// ModelProber makes a provider's test request. *models.Client implements
// it.
type ModelProber interface {
	Probe(ctx context.Context, p models.Provider) error
}

type modelProviderJSON struct {
	Role       string       `json:"role"`
	Kind       string       `json:"kind"`
	BaseURL    string       `json:"base_url"`
	Model      string       `json:"model"`
	Dimensions *int         `json:"dimensions"`
	HasAPIKey  bool         `json:"has_api_key"`
	UpdatedAt  time.Time    `json:"updated_at"`
	Reembed    *reembedJSON `json:"reembed"`
}

type reembedJSON struct {
	Done  int64 `json:"done"`
	Total int64 `json:"total"`
}

func fromModelProvider(p store.ModelProvider) *modelProviderJSON {
	return &modelProviderJSON{Role: p.Role, Kind: p.Kind, BaseURL: p.BaseURL, Model: p.Model, Dimensions: p.Dimensions,
		HasAPIKey: p.APIKeyRef != nil, UpdatedAt: p.UpdatedAt.UTC()}
}

// withReembed adds the re-embed progress to an embeddings provider: the
// items embedded with its model so far, while embeddings of another model
// remain.
func (a *API) withReembed(ctx context.Context, ws Workspace, j *modelProviderJSON) error {
	if j == nil || j.Role != models.RoleEmbeddings {
		return nil
	}
	progress, err := ws.DB.EmbeddingProgress(ctx, store.EmbeddingModel{Model: j.Model, Dimensions: j.Dimensions})
	if err != nil {
		return err
	}
	if progress.Other > 0 {
		j.Reembed = &reembedJSON{Done: progress.Current, Total: progress.Items}
	}
	return nil
}

// requireSessionAdmin lets only owners and admins with a session through.
func (a *API) requireSessionAdmin(w http.ResponseWriter, r *http.Request) (Principal, bool) {
	p, ok := a.requireSessionPerson(w, r)
	if ok && p.Role != "owner" && p.Role != "admin" {
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "permission.denied")
		return p, false
	}
	return p, ok
}

// providerRole reads the {role} path segment, or answers 404.
func (a *API) providerRole(w http.ResponseWriter, r *http.Request) (string, bool) {
	role := r.PathValue("role")
	if role != models.RoleChat && role != models.RoleEmbeddings {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "problem.not_found")
		return "", false
	}
	return role, true
}

// keyPurpose binds a sealed API key to its workspace and role.
func keyPurpose(ws Workspace, role string) string {
	return models.KeyPurpose(ws.ID, role)
}

// listModelProviders is GET /v1/model-providers.
func (a *API) listModelProviders(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireSessionAdmin(w, r); !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	providers, err := ws.DB.ListModelProviders(r.Context())
	if err != nil {
		a.internalError(w, r, "list model providers", err)
		return
	}
	out := map[string]*modelProviderJSON{models.RoleChat: nil, models.RoleEmbeddings: nil}
	for role, p := range providers {
		out[role] = fromModelProvider(p)
		if err := a.withReembed(r.Context(), ws, out[role]); err != nil {
			a.internalError(w, r, "list model providers", err)
			return
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// setModelProvider is PUT /v1/model-providers/{role}.
func (a *API) setModelProvider(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireSessionAdmin(w, r)
	if !ok {
		return
	}
	role, ok := a.providerRole(w, r)
	if !ok {
		return
	}
	var in struct {
		Kind       string          `json:"kind"`
		BaseURL    string          `json:"base_url"`
		Model      string          `json:"model"`
		Dimensions *int            `json:"dimensions"`
		APIKey     json.RawMessage `json:"api_key"` // absent, null or a string
	}
	if !a.decodeJSONBody(w, r, &in, false) {
		return
	}
	var apiKey *string
	if len(in.APIKey) > 0 && string(in.APIKey) != "null" {
		if err := json.Unmarshal(in.APIKey, &apiKey); err != nil || *apiKey == "" || len(*apiKey) > 4096 {
			writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/api_key")
			return
		}
	}
	u, err := url.Parse(in.BaseURL)
	switch {
	case in.Kind != models.KindOpenAICompatible && in.Kind != models.KindAnthropic:
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/kind")
		return
	case err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(in.BaseURL) > 2048 || (u.Scheme != "https" && u.Scheme != "http"):
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/base_url")
		return
	case in.Model == "" || len([]rune(in.Model)) > 200 || !validText(in.Model):
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/model")
		return
	case in.Dimensions != nil && (role != models.RoleEmbeddings || *in.Dimensions < 1 || *in.Dimensions > 16000):
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/dimensions")
		return
	case !models.Supports(in.Kind, role):
		writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "model_provider.role_unsupported")
		return
	case !a.providerHostAllowed(u):
		writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "model_provider.host_not_allowed")
		return
	case apiKey != nil && a.opts.SecretKey == nil:
		writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "model_provider.secret_key_missing")
		return
	}

	ws, _ := WorkspaceFrom(r.Context())
	current, err := ws.DB.ListModelProviders(r.Context())
	if err != nil {
		a.internalError(w, r, "read model providers", err)
		return
	}
	old, had := current[role]
	id := a.opts.IDs.NewID().String()
	if had {
		id = old.ID
	}
	// The key to use and store: a new one, the stored one when the kind
	// and host are unchanged and none was given, or none.
	var plainKey string
	var sealed *string
	switch {
	case apiKey != nil:
		plainKey = *apiKey
		s := a.opts.SecretKey.Seal(plainKey, keyPurpose(ws, role))
		sealed = &s
	case len(in.APIKey) == 0 && had && old.APIKeyRef != nil && old.Kind == in.Kind && old.BaseURL == in.BaseURL:
		if a.opts.SecretKey != nil {
			plainKey, err = a.opts.SecretKey.Open(*old.APIKeyRef, keyPurpose(ws, role))
		}
		if a.opts.SecretKey == nil || errors.Is(err, secrets.ErrUndecryptable) {
			writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "model_provider.api_key_unreadable")
			return
		}
		sealed = old.APIKeyRef
	}
	keyChanged := apiKey != nil || (had && old.APIKeyRef != nil && sealed == nil)

	prober := a.opts.Models
	if prober == nil {
		prober = &models.Client{}
	}
	if err := prober.Probe(r.Context(), models.Provider{Role: role, Kind: in.Kind, BaseURL: in.BaseURL, Model: in.Model,
		Dimensions: in.Dimensions, APIKey: plainKey}); err != nil {
		if r.Context().Err() != nil {
			return
		}
		detail := "no answer"
		var pe *models.ProbeError
		if errors.As(err, &pe) {
			detail = pe.Detail()
		}
		writeProblemDetail(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "model_provider.unreachable", detail)
		return
	}

	now := a.opts.Clock.Now()
	var saved store.ModelProvider
	err = ws.DB.InTx(r.Context(), func(tx *store.Tx) error {
		saved, err = tx.SaveModelProvider(r.Context(), store.ModelProvider{ID: id, Role: role, Kind: in.Kind, BaseURL: in.BaseURL,
			Model: in.Model, Dimensions: in.Dimensions, APIKeyRef: sealed}, p.Actor.ID, now)
		if err != nil {
			return err
		}
		payload, err := json.Marshal(map[string]any{"role": role, "kind": in.Kind, "base_url": in.BaseURL, "model": in.Model,
			"dimensions": in.Dimensions, "api_key_changed": keyChanged})
		if err != nil {
			return err
		}
		return a.appendModelProviderEvent(r.Context(), tx, p, "model_provider.updated", saved.ID, payload, now)
	})
	if err != nil {
		a.internalError(w, r, "save model provider", err)
		return
	}
	a.streams.notify(ws.ID)
	out := fromModelProvider(saved)
	if err := a.withReembed(r.Context(), ws, out); err != nil {
		a.internalError(w, r, "save model provider", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// removeModelProvider is DELETE /v1/model-providers/{role}.
func (a *API) removeModelProvider(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireSessionAdmin(w, r)
	if !ok {
		return
	}
	role, ok := a.providerRole(w, r)
	if !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	now := a.opts.Clock.Now()
	err := ws.DB.InTx(r.Context(), func(tx *store.Tx) error {
		old, err := tx.LockModelProvider(r.Context(), role)
		if err != nil {
			return err
		}
		if err := tx.DeleteModelProvider(r.Context(), role); err != nil {
			return err
		}
		payload, err := json.Marshal(map[string]any{"role": role})
		if err != nil {
			return err
		}
		return a.appendModelProviderEvent(r.Context(), tx, p, "model_provider.removed", old.ID, payload, now)
	})
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "model_provider.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "remove model provider", err)
		return
	}
	a.streams.notify(ws.ID)
	w.WriteHeader(http.StatusNoContent)
}

// appendModelProviderEvent records a change of a provider, which only
// owners and admins may see, in the transaction that makes it.
func (a *API) appendModelProviderEvent(ctx context.Context, tx *store.Tx, p Principal, eventType, subjectID string, payload json.RawMessage, at time.Time) error {
	_, err := tx.AppendEvent(ctx, store.NewEvent{
		ID: a.opts.IDs.NewID().String(), Type: eventType, SchemaVersion: 1,
		ActorID: p.Actor.ID, OnBehalfOfID: p.OnBehalfOfID,
		Subject: store.Subject{Kind: "model_provider", ID: subjectID},
		Payload: payload, Visibility: store.VisibilityAdmins, OccurredAt: at,
	})
	return err
}

// providerHostAllowed applies the operator's policy to a base URL.
func (a *API) providerHostAllowed(u *url.URL) bool {
	pol := a.opts.ModelProviders
	if u.Scheme != "https" && (u.Scheme != "http" || !pol.AllowHTTP) {
		return false
	}
	if len(pol.AllowedHosts) == 0 {
		return true
	}
	return slices.ContainsFunc(pol.AllowedHosts, func(h string) bool { return strings.EqualFold(h, u.Hostname()) })
}
