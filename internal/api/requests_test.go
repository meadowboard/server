package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestObserve_RequestIDsAndLogs(t *testing.T) {
	env := newTestEnv(t)
	var logs bytes.Buffer
	h := Observe(env.api, env.ids, env.clock, slog.New(slog.NewJSONHandler(&logs, nil)), env.api.Route)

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
