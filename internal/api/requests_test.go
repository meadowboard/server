package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/metrics"
)

func TestObserve_RequestIDsAndLogs(t *testing.T) {
	env := newTestEnv(t)
	var logs bytes.Buffer
	reg := metrics.NewRegistry()
	h := Observe(env.api, env.ids, env.clock, slog.New(slog.NewJSONHandler(&logs, nil)), NewMetrics(reg, "v1.2.3"), env.api.Route)

	req := httptest.NewRequest(http.MethodGet, "/v1/items/not-a-uuid", nil)
	req.Header.Set("Authorization", "Bearer "+env.issue(t, testHumanID, "", "items:read"))
	req.Header.Set(RequestIDHeader, "chosen-by-the-client")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	id := rec.Header().Get(RequestIDHeader)
	if !isUUID(id) || id == "chosen-by-the-client" {
		t.Fatalf("request id = %q", id)
	}
	var p Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || p.Instance != "urn:uuid:"+id {
		t.Fatalf("problem = %+v (%v), want instance urn:uuid:%s", p, err, id)
	}
	var line map[string]any
	if err := json.Unmarshal(logs.Bytes(), &line); err != nil {
		t.Fatalf("log %q: %v", logs.String(), err)
	}
	want := map[string]any{"msg": "request", "level": "INFO", "method": "GET", "route": "/v1/items/{itemId}", "status": float64(404), "request_id": id}
	for k, v := range want {
		if line[k] != v {
			t.Errorf("log %s = %v, want %v", k, line[k], v)
		}
	}
	if _, ok := line["duration_ms"]; !ok {
		t.Error("log has no duration_ms")
	}
	if strings.Contains(logs.String(), "Bearer") || strings.Contains(logs.String(), "mbat_") {
		t.Fatalf("log leaks the token: %s", logs.String())
	}

	var text bytes.Buffer
	if err := reg.WriteText(&text); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`meadowboard_build_info{version="v1.2.3",go_version="go`,
		`meadowboard_http_requests_total{method="GET",route="/v1/items/{itemId}",code="404"} 1`,
		`meadowboard_http_request_duration_seconds_count{method="GET",route="/v1/items/{itemId}"} 1`,
	} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("metrics lack %s:\n%s", want, text.String())
		}
	}
}

func TestMetrics_MutationsAndRateLimits(t *testing.T) {
	env := newTestEnv(t)
	reg := metrics.NewRegistry()
	m := NewMetrics(reg, "test")
	env.api.opts.Metrics = m
	env.api.limits = newRateLimiter(env.clock, RateLimits{Mutations: 2})
	env.api.limits.metrics = m
	token := env.issue(t, testHumanID, "", "projects:write")
	decodeResult(t, env.mutate(t, token, createProjectBody(1, newProject, "WEB")))
	unknown := createProjectBody(2, newProject, "WEB")
	unknown["name"] = "noSuchMutation"
	env.mutate(t, token, unknown)
	if rec := env.mutate(t, token, createProjectBody(3, newProject, "WEB")); rec.Code != 429 {
		t.Fatalf("third mutation: status %d, want 429", rec.Code)
	}
	var text bytes.Buffer
	if err := reg.WriteText(&text); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`meadowboard_mutations_total{name="createProject",status="applied"} 1`,
		`meadowboard_mutations_total{name="other",status="rejected"} 1`,
		`meadowboard_rate_limited_total{limit="mutations"} 1`,
	} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("metrics lack %s:\n%s", want, text.String())
		}
	}
	if strings.Contains(text.String(), "noSuchMutation") {
		t.Error("a client-chosen name became a label value")
	}
}

func TestRoute(t *testing.T) {
	env := newTestEnv(t)
	for path, want := range map[string]string{
		"/v1/me":                 "/v1/me",
		"/v1/items/abc":          "/v1/items/{itemId}",
		"/v1/items/abc/comments": "/v1/items/{itemId}/comments",
		"/v1/no-such-thing":      "other",
	} {
		if got := env.api.Route(httptest.NewRequest(http.MethodGet, path, nil)); got != want {
			t.Errorf("Route(%s) = %q, want %q", path, got, want)
		}
	}
	for pattern, want := range map[string]string{"GET /healthz": "/healthz", "/v1/": "other", "": "other", "/mcp": "/mcp"} {
		if got := RoutePattern(pattern); got != want {
			t.Errorf("RoutePattern(%q) = %q, want %q", pattern, got, want)
		}
	}
}
