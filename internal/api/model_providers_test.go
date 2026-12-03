package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/models"
	"github.com/meadowboard/server/internal/secrets"
	"github.com/meadowboard/server/internal/store"
)

// fakeProber records test requests and fails them with err.
type fakeProber struct {
	err    error
	probes []models.Provider
}

func (f *fakeProber) Probe(_ context.Context, p models.Provider) error {
	f.probes = append(f.probes, p)
	return f.err
}

type providersEnv struct {
	*proposalsEnv
	prober *fakeProber
}

func newProvidersEnv(t *testing.T) *providersEnv {
	t.Helper()
	env := newProposalsEnv(t)
	key, err := secrets.ParseKey(secrets.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	prober := &fakeProber{}
	env.api.opts.SecretKey = key
	env.api.opts.Models = prober
	return &providersEnv{proposalsEnv: env, prober: prober}
}

// call calls a model provider handler as a person with a session and a
// workspace role.
func (e *providersEnv) call(t *testing.T, role string, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	actor, err := e.db.GetActor(t.Context(), testHumanID)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if i := strings.LastIndex(path, "/"); strings.Count(path, "/") == 3 {
		req.SetPathValue("role", path[i+1:])
	}
	ctx := context.WithValue(req.Context(), workspaceKey{}, Workspace{ID: "0193a5e0-0000-7000-8000-0000000000ws", DB: e.db})
	ctx = context.WithValue(ctx, principalKey{}, Principal{Actor: actor, OnBehalfOfID: testHumanID, Role: role, AllScopes: true})
	rec := httptest.NewRecorder()
	handler := map[string]http.HandlerFunc{http.MethodGet: e.api.listModelProviders, http.MethodPut: e.api.setModelProvider, http.MethodDelete: e.api.removeModelProvider}[method]
	handler(rec, req.WithContext(ctx))
	return rec
}

func (e *providersEnv) list(t *testing.T) map[string]*modelProviderJSON {
	t.Helper()
	rec := e.call(t, "admin", http.MethodGet, "/v1/model-providers", "")
	var out map[string]*modelProviderJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	return out
}

func wantProblem(t *testing.T, rec *httptest.ResponseRecorder, status int, reason string) {
	t.Helper()
	var p struct {
		ReasonKey string `json:"reason_key"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	if rec.Code != status || p.ReasonKey != reason {
		t.Fatalf("answer = %d %s, want %d %s", rec.Code, rec.Body, status, reason)
	}
}

func TestModelProviders_ConfigureReplaceAndRemove(t *testing.T) {
	env := newProvidersEnv(t)
	if got := env.list(t); len(got) != 2 || got["chat"] != nil || got["embeddings"] != nil {
		t.Fatalf("empty list = %+v", got)
	}

	rec := env.call(t, "owner", http.MethodPut, "/v1/model-providers/embeddings",
		`{"kind":"openai_compatible","base_url":"https://api.example.org/v1","model":"embed-1","dimensions":768,"api_key":"sk-secret-1"}`)
	var saved modelProviderJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil || rec.Code != http.StatusOK || !saved.HasAPIKey || *saved.Dimensions != 768 || saved.Role != "embeddings" {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "sk-secret") {
		t.Fatal("the answer shows the key")
	}
	if p := env.prober.probes[0]; p.APIKey != "sk-secret-1" || p.BaseURL != "https://api.example.org/v1" || p.Role != "embeddings" {
		t.Fatalf("probe = %+v", p)
	}
	// Stored sealed, never in plain text.
	stored, err := env.db.ListModelProviders(t.Context())
	if err != nil || stored["embeddings"].APIKeyRef == nil || strings.Contains(*stored["embeddings"].APIKeyRef, "sk-secret") {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
	ev := env.lastEvent(t, "model_provider.updated")
	if ev.Visibility != store.VisibilityAdmins || ev.Subject.Kind != "model_provider" || strings.Contains(string(ev.Payload), "sk-secret") ||
		!strings.Contains(string(ev.Payload), `"api_key_changed": true`) {
		t.Fatalf("event = %+v %s", ev, ev.Payload)
	}

	// Omitting the key keeps it while the kind and host stay the same.
	rec = env.call(t, "admin", http.MethodPut, "/v1/model-providers/embeddings",
		`{"kind":"openai_compatible","base_url":"https://api.example.org/v1","model":"embed-2"}`)
	if rec.Code != http.StatusOK || env.prober.probes[1].APIKey != "sk-secret-1" {
		t.Fatalf("PUT = %d %s, probe %+v", rec.Code, rec.Body, env.prober.probes[1])
	}
	if ev := env.lastEvent(t, "model_provider.updated"); !strings.Contains(string(ev.Payload), `"api_key_changed": false`) || ev.Subject.ID != stored["embeddings"].ID {
		t.Fatalf("event = %s", ev.Payload)
	}
	// A different host never gets the stored key.
	rec = env.call(t, "admin", http.MethodPut, "/v1/model-providers/embeddings",
		`{"kind":"openai_compatible","base_url":"https://other.example.org/v1","model":"embed-2"}`)
	if rec.Code != http.StatusOK || env.prober.probes[2].APIKey != "" || strings.Contains(rec.Body.String(), `"has_api_key":true`) {
		t.Fatalf("PUT = %d %s, probe %+v", rec.Code, rec.Body, env.prober.probes[2])
	}

	// A failed test request saves nothing.
	env.prober.err = &models.ProbeError{Status: 401}
	rec = env.call(t, "admin", http.MethodPut, "/v1/model-providers/chat", `{"kind":"anthropic","base_url":"https://api.example.org","model":"m","api_key":"k"}`)
	wantProblem(t, rec, http.StatusUnprocessableEntity, "model_provider.unreachable")
	if !strings.Contains(rec.Body.String(), "HTTP 401") {
		t.Fatalf("detail = %s", rec.Body)
	}
	if got := env.list(t); got["chat"] != nil {
		t.Fatalf("saved after a failed test: %+v", got["chat"])
	}

	if rec := env.call(t, "admin", http.MethodDelete, "/v1/model-providers/embeddings", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d %s", rec.Code, rec.Body)
	}
	if ev := env.lastEvent(t, "model_provider.removed"); ev.Visibility != store.VisibilityAdmins || string(ev.Payload) != `{"role": "embeddings"}` {
		t.Fatalf("event = %+v %s", ev, ev.Payload)
	}
	wantProblem(t, env.call(t, "admin", http.MethodDelete, "/v1/model-providers/embeddings", ""), http.StatusNotFound, "model_provider.not_found")
}

func TestModelProviders_Validation(t *testing.T) {
	env := newProvidersEnv(t)
	put := func(role, body string) *httptest.ResponseRecorder {
		return env.call(t, "admin", http.MethodPut, "/v1/model-providers/"+role, body)
	}
	wantProblem(t, put("embeddings", `{"kind":"anthropic","base_url":"https://a.example.org","model":"m"}`), http.StatusUnprocessableEntity, "model_provider.role_unsupported")
	wantProblem(t, put("chat", `{"kind":"openai_compatible","base_url":"http://a.example.org","model":"m"}`), http.StatusUnprocessableEntity, "model_provider.host_not_allowed")
	wantProblem(t, put("chat", `{"kind":"openai_compatible","base_url":"https://u:p@a.example.org","model":"m"}`), http.StatusBadRequest, "problem.bad_request")
	wantProblem(t, put("chat", `{"kind":"openai_compatible","base_url":"https://a.example.org","model":"m","dimensions":8}`), http.StatusBadRequest, "problem.bad_request")
	wantProblem(t, put("chat", `{"kind":"other","base_url":"https://a.example.org","model":"m"}`), http.StatusBadRequest, "problem.bad_request")
	wantProblem(t, put("chat", `{"kind":"openai_compatible","base_url":"https://a.example.org","model":""}`), http.StatusBadRequest, "problem.bad_request")
	wantProblem(t, put("vision", `{"kind":"openai_compatible","base_url":"https://a.example.org","model":"m"}`), http.StatusNotFound, "problem.not_found")
	if len(env.prober.probes) != 0 {
		t.Fatalf("probed %d times", len(env.prober.probes))
	}

	// The operator's policy: plain http, and an allow-list of hosts.
	env.api.opts.ModelProviders = ModelProviderPolicy{AllowHTTP: true, AllowedHosts: []string{"ollama.internal"}}
	if rec := put("chat", `{"kind":"openai_compatible","base_url":"http://Ollama.internal:11434/v1","model":"llama","api_key":null}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	wantProblem(t, put("chat", `{"kind":"openai_compatible","base_url":"https://api.example.org/v1","model":"m"}`), http.StatusUnprocessableEntity, "model_provider.host_not_allowed")

	// Without a secret key, no key can be stored or reused.
	env.api.opts.ModelProviders = ModelProviderPolicy{}
	rec := put("embeddings", `{"kind":"openai_compatible","base_url":"https://a.example.org","model":"m","api_key":"k"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	env.api.opts.SecretKey = nil
	wantProblem(t, put("chat", `{"kind":"openai_compatible","base_url":"https://a.example.org","model":"m","api_key":"k"}`), http.StatusUnprocessableEntity, "model_provider.secret_key_missing")
	wantProblem(t, put("embeddings", `{"kind":"openai_compatible","base_url":"https://a.example.org","model":"m2"}`), http.StatusUnprocessableEntity, "model_provider.api_key_unreadable")
	// A changed secret key can't open the stored one either.
	env.api.opts.SecretKey, _ = secrets.ParseKey(secrets.NewKey())
	wantProblem(t, put("embeddings", `{"kind":"openai_compatible","base_url":"https://a.example.org","model":"m2"}`), http.StatusUnprocessableEntity, "model_provider.api_key_unreadable")
}

func TestModelProviders_OnlyAdminsWithASession(t *testing.T) {
	env := newProvidersEnv(t)
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		path := "/v1/model-providers/chat"
		if method == http.MethodGet {
			path = "/v1/model-providers"
		}
		wantProblem(t, env.call(t, "member", method, path, `{"kind":"openai_compatible","base_url":"https://a.example.org","model":"m"}`),
			http.StatusForbidden, "permission.denied")
	}
	// A token, even an owner's, is not a session.
	rec := env.get("/v1/model-providers", "Bearer "+env.token)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("with a token = %d %s", rec.Code, rec.Body)
	}
}
