package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// assist calls assistSetup as the test person with a workspace role, with
// a session (session true) or a bearer token.
func (e *proposalsEnv) assist(t *testing.T, role string, session bool, body string) *httptest.ResponseRecorder {
	t.Helper()
	actor, err := e.db.GetActor(t.Context(), testHumanID)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/assistant/setup", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	ctx := context.WithValue(req.Context(), workspaceKey{}, Workspace{ID: "0193a5e0-0000-7000-8000-0000000000ws", DB: e.db})
	ctx = context.WithValue(ctx, principalKey{}, Principal{Actor: actor, OnBehalfOfID: testHumanID, Role: role, AllScopes: session})
	rec := httptest.NewRecorder()
	e.api.assistSetup(rec, req.WithContext(ctx))
	return rec
}

func TestAssistSetup_Request(t *testing.T) {
	env := newProposalsEnv(t)
	msg := func(role, content string) map[string]string {
		return map[string]string{"role": role, "content": content}
	}
	body := func(v map[string]any) string {
		raw, _ := json.Marshal(v)
		return string(raw)
	}
	valid := body(map[string]any{"messages": []any{msg("user", "We are a design agency.")}, "locale": "cs"})

	wantProblem(t, env.assist(t, "member", true, valid), http.StatusForbidden, "permission.denied")
	wantProblem(t, env.assist(t, "admin", false, valid), http.StatusForbidden, "permission.denied")

	tests := []struct {
		name, body, detail string
	}{
		{"no messages", body(map[string]any{"messages": []any{}, "locale": "en"}), "/messages"},
		{"system role", body(map[string]any{"messages": []any{msg("system", "x"), msg("user", "y")}, "locale": "en"}), "/messages/0/role"},
		{"last from assistant", body(map[string]any{"messages": []any{msg("user", "x"), msg("assistant", "y")}, "locale": "en"}), "/messages/1/role"},
		{"empty content", body(map[string]any{"messages": []any{msg("user", "")}, "locale": "en"}), "/messages/0/content"},
		{"long content", body(map[string]any{"messages": []any{msg("user", strings.Repeat("é", 8001))}, "locale": "en"}), "/messages/0/content"},
		{"bad locale", body(map[string]any{"messages": []any{msg("user", "x")}, "locale": "en_GB"}), "/locale"},
		{"bad change set", body(map[string]any{"messages": []any{msg("user", "x")}, "locale": "en", "change_set_id": "draft"}), "/change_set_id"},
		{"unknown field", body(map[string]any{"messages": []any{msg("user", "x")}, "locale": "en", "tools": []any{}}), "/tools"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := env.assist(t, "admin", true, tt.body)
			wantProblem(t, rec, http.StatusBadRequest, "problem.bad_request")
			if p := problemOf(t, rec); p.Detail != tt.detail {
				t.Errorf("detail = %q, want %q", p.Detail, tt.detail)
			}
		})
	}
	big := body(map[string]any{"messages": []any{msg("user", strings.Repeat("x", 8000))}, "locale": "en", "pad": strings.Repeat("x", 256<<10)})
	wantProblem(t, env.assist(t, "admin", true, big), http.StatusRequestEntityTooLarge, "problem.too_large")

	// No chat model is configured.
	long := []any{}
	for range 19 {
		long = append(long, msg("user", "a"), msg("assistant", "b"))
	}
	long = append(long, msg("user", "c"))
	for _, role := range []string{"owner", "admin"} {
		rec := env.assist(t, role, true, body(map[string]any{"messages": long, "locale": "de-AT", "change_set_id": changeSetA}))
		wantProblem(t, rec, http.StatusConflict, "assistant.chat_unavailable")
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
		}
	}
}
