package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/metrics"
	"github.com/meadowboard/server/internal/models"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/system"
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

// scriptedModel is a fake chat model. Each turn function gets the request
// and returns the answer; once they run out it answers "Done.". It keeps
// every request, to check what the provider would have received.
type scriptedModel struct {
	turns    []func(req models.ChatRequest) (models.ChatResponse, error)
	requests []models.ChatRequest
}

func (s *scriptedModel) Chat(_ context.Context, p models.Provider, req models.ChatRequest) (models.ChatResponse, error) {
	if p.Role != models.RoleChat || p.Model != "chat-model" {
		return models.ChatResponse{}, fmt.Errorf("provider %+v", p)
	}
	s.requests = append(s.requests, req)
	if len(s.turns) == 0 {
		return models.ChatResponse{Text: "Done.", Stop: models.StopEnd}, nil
	}
	turn := s.turns[0]
	s.turns = s.turns[1:]
	return turn(req)
}

// sent is everything the fake provider received, as one text.
func (s *scriptedModel) sent() string {
	raw, _ := json.Marshal(s.requests)
	return string(raw)
}

func toolCall(id, name string, args any) func(models.ChatRequest) (models.ChatResponse, error) {
	return func(models.ChatRequest) (models.ChatResponse, error) {
		raw, _ := json.Marshal(args)
		return models.ChatResponse{ToolCalls: []models.ToolCall{{ID: id, Name: name, Arguments: string(raw)}}, Stop: models.StopToolCalls}, nil
	}
}

// lastResult is the text of the last tool result in a request.
func lastResult(req models.ChatRequest) string {
	return req.Messages[len(req.Messages)-1].Text
}

func newAssistantEnv(t *testing.T) (*mcpEnv, *scriptedModel) {
	t.Helper()
	env := newMCPEnv(t)
	env.api.opts.Log = slog.New(slog.NewTextHandler(testWriter{t}, nil))
	// The assistant makes its own mutation ids, which must be recent.
	env.api.opts.IDs = system.UUIDv7{}
	env.api.SetMCP(env.mcp)
	model := &scriptedModel{}
	env.api.opts.Chat = model
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}
	if err := env.db.InTx(t.Context(), func(tx *store.Tx) error {
		_, err := tx.SaveModelProvider(t.Context(), store.ModelProvider{ID: "0193a5e0-0000-7000-8000-0000000000a1", Role: models.RoleChat, Kind: models.KindOpenAICompatible,
			BaseURL: "https://llm.example/v1", Model: "chat-model"}, testHumanID, env.clock.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return env, model
}

func assistBody(changeSetID string, texts ...string) string {
	var msgs []any
	for i, text := range texts {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		msgs = append(msgs, map[string]string{"role": role, "content": text})
	}
	body := map[string]any{"messages": msgs, "locale": "en"}
	if changeSetID != "" {
		body["change_set_id"] = changeSetID
	}
	raw, _ := json.Marshal(body)
	return string(raw)
}

type assistantAnswer struct {
	Message struct {
		Role, Content string
	} `json:"message"`
	ChangeSetID *string `json:"change_set_id"`
	ToolCalls   int     `json:"tool_calls"`
	Truncated   bool    `json:"truncated"`
}

func TestAssistSetup_DraftsAChangeSet(t *testing.T) {
	env, model := newAssistantEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "Embargoed merger plan", "body_md": "Top secret body", "confidential": true}))

	var changeSetID string
	model.turns = []func(models.ChatRequest) (models.ChatResponse, error){
		toolCall("1", "get_config", map[string]any{}),
		toolCall("2", "list_members", map[string]any{}),
		toolCall("3", "render_playbook", map[string]any{"playbookId": "core.agency", "answers": map[string]any{"client_name": "Acme", "project_key": "ACME"}}),
		func(req models.ChatRequest) (models.ChatResponse, error) {
			var rendered struct {
				Title string `json:"title"`
				Steps []any  `json:"steps"`
			}
			if err := json.Unmarshal([]byte(lastResult(req)), &rendered); err != nil {
				return models.ChatResponse{}, fmt.Errorf("render result: %w", err)
			}
			return toolCall("4", "create_change_set", map[string]any{"title": rendered.Title, "rationale_md": "An agency.", "steps": rendered.Steps})(req)
		},
		func(req models.ChatRequest) (models.ChatResponse, error) {
			text := lastResult(req)
			i := strings.Index(text, "The change set's id is ")
			if i < 0 {
				return models.ChatResponse{}, fmt.Errorf("create result %q", text)
			}
			changeSetID = strings.TrimSuffix(text[i+len("The change set's id is "):], ".")
			return toolCall("5", "preview_change_set", map[string]any{"changeSetId": changeSetID})(req)
		},
		toolCall("6", "apply_change_set", map[string]any{"change_set_id": "x"}),
		toolCall("7", "set_status", map[string]any{}),
		func(models.ChatRequest) (models.ChatResponse, error) {
			return models.ChatResponse{Text: "I drafted a client project for Acme.", Stop: models.StopEnd}, nil
		},
	}
	rec := env.assist(t, "admin", true, assistBody("", "We are a design agency. Our first client is Acme."))
	var got assistantAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("assist = %d %s", rec.Code, rec.Body)
	}
	if got.Message.Content != "I drafted a client project for Acme." || got.ChangeSetID == nil || *got.ChangeSetID != changeSetID || got.ToolCalls != 7 || got.Truncated {
		t.Fatalf("answer = %+v", got)
	}

	// The draft is the assistant's, for the person, who can apply it.
	agent, err := env.db.BuiltinAgent(t.Context(), testHumanID, "setup_assistant")
	if err != nil || agent.DisplayName != "msg:assistant.setup.agent_name" || !slices.Equal(agent.GrantedScopes, assistantScopes) {
		t.Fatalf("agent = %+v, %v", agent, err)
	}
	cs, err := env.db.GetChangeSet(t.Context(), store.Viewer{ActorID: testHumanID, PrincipalID: testHumanID, Role: "admin", AllScopes: true, Now: env.clock.Now()}, changeSetID)
	if err != nil || cs.AuthorID != agent.ActorID || cs.OnBehalfOfID != testHumanID || cs.Status != "open" {
		t.Fatalf("change set = %+v, %v", cs, err)
	}
	decodeResult(t, env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetID, "expected_config_version": env.config(t, env.token).ConfigVersion}))
	cfg := env.config(t, env.token)
	if !slices.ContainsFunc(cfg.Projects, func(p configProjectJSON) bool { return p.Project.Key == "ACME" }) {
		t.Fatalf("projects = %+v", cfg.Projects)
	}

	// The model was refused what isn't allowed, and saw no item content
	// and no email address.
	sent := model.sent()
	for _, leak := range []string{"Embargoed merger plan", "Top secret body", "@"} {
		if strings.Contains(sent, leak) {
			t.Errorf("the provider received %q", leak)
		}
	}
	if !strings.Contains(sent, `There is no tool called \"apply_change_set\".`) || !strings.Contains(sent, "Ada") {
		t.Errorf("the provider didn't get the expected results")
	}

	// The token was issued for the turn and revoked after it.
	issued, revoked := env.lastEvent(t, "token.issued"), env.lastEvent(t, "token.revoked")
	if issued.ActorID != agent.ActorID || issued.OnBehalfOfID != testHumanID || revoked.ActorID != agent.ActorID {
		t.Fatalf("token events: issued %+v, revoked %+v", issued, revoked)
	}

	// The next turn continues with the same agent and the same draft.
	model.turns = nil
	rec = env.assist(t, "admin", true, assistBody(changeSetID, "We are a design agency.", "I drafted it.", "Thanks"))
	var second assistantAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &second); err != nil || rec.Code != http.StatusOK || second.ChangeSetID != nil {
		t.Fatalf("second turn = %d %s", rec.Code, rec.Body)
	}
	if again, _ := env.db.BuiltinAgent(t.Context(), testHumanID, "setup_assistant"); again.ActorID != agent.ActorID {
		t.Fatal("a second agent was created")
	}
	last := model.requests[len(model.requests)-1]
	if !strings.Contains(last.System, changeSetID) || len(last.Messages) != 3 || last.Messages[1].Role != models.ChatAssistant {
		t.Fatalf("second turn request = %+v", last)
	}
}

func TestAssistSetup_Failures(t *testing.T) {
	env, model := newAssistantEnv(t)
	body := assistBody("", "Set us up.")

	// A provider failure after a saved draft names the draft.
	model.turns = []func(models.ChatRequest) (models.ChatResponse, error){
		toolCall("1", "create_change_set", map[string]any{"title": "Start", "steps": labelSteps(map[string]any{"$new": "bug"})}),
		func(models.ChatRequest) (models.ChatResponse, error) {
			return models.ChatResponse{}, &models.ChatError{Status: 529, Err: errors.New("overloaded")}
		},
	}
	rec := env.assist(t, "admin", true, body)
	wantProblem(t, rec, http.StatusBadGateway, "assistant.provider_failed")
	var p struct {
		Detail      string `json:"detail"`
		ChangeSetID string `json:"change_set_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || p.Detail != "HTTP 529" || !isUUID(p.ChangeSetID) {
		t.Fatalf("problem = %s", rec.Body)
	}
	if ev := env.lastEvent(t, "token.revoked"); ev.ActorID == "" {
		t.Fatal("the token wasn't revoked after a failure")
	}

	// A disabled assistant is off for the person.
	agent, err := env.db.BuiltinAgent(t.Context(), testHumanID, "setup_assistant")
	if err != nil {
		t.Fatal(err)
	}
	wantApplied(t, env.asSession(t, testHumanID, "admin", "disableAgent", map[string]any{"agent_id": agent.ActorID}))
	wantProblem(t, env.assist(t, "admin", true, body), http.StatusForbidden, "assistant.agent_disabled")
	wantApplied(t, env.asSession(t, testHumanID, "admin", "enableAgent", map[string]any{"agent_id": agent.ActorID}))

	// Members never reach the provider.
	n := len(model.requests)
	wantProblem(t, env.assist(t, "member", true, body), http.StatusForbidden, "permission.denied")
	if len(model.requests) != n {
		t.Fatal("a member's request reached the provider")
	}

	// Without a chat provider, or with a key that can't be opened, the
	// assistant is unavailable.
	ref := "sealed-with-another-key"
	if err := env.db.InTx(t.Context(), func(tx *store.Tx) error {
		_, err := tx.SaveModelProvider(t.Context(), store.ModelProvider{ID: "0193a5e0-0000-7000-8000-0000000000a1", Role: models.RoleChat, Kind: models.KindAnthropic,
			BaseURL: "https://llm.example", Model: "chat-model", APIKeyRef: &ref}, testHumanID, env.clock.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	wantProblem(t, env.assist(t, "admin", true, body), http.StatusConflict, "assistant.chat_unavailable")
	if err := env.db.InTx(t.Context(), func(tx *store.Tx) error { return tx.DeleteModelProvider(t.Context(), models.RoleChat) }); err != nil {
		t.Fatal(err)
	}
	wantProblem(t, env.assist(t, "admin", true, body), http.StatusConflict, "assistant.chat_unavailable")
}

// testWriter sends log lines to the test log.
type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Helper()
	w.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

func TestAssistSetup_OneInFlight(t *testing.T) {
	env, model := newAssistantEnv(t)
	reg := metrics.NewRegistry()
	m := NewMetrics(reg, "test")
	env.api.opts.Metrics = m
	env.api.limits.metrics = m
	var logs bytes.Buffer
	env.api.opts.Log = slog.New(slog.NewJSONHandler(&logs, nil))

	entered, release := make(chan struct{}), make(chan struct{})
	model.turns = []func(models.ChatRequest) (models.ChatResponse, error){
		func(models.ChatRequest) (models.ChatResponse, error) {
			close(entered)
			<-release
			return models.ChatResponse{Text: "First.", Stop: models.StopEnd}, nil
		},
	}
	body := assistBody("", "We make furniture.")
	first := make(chan *httptest.ResponseRecorder)
	go func() { first <- env.assist(t, "admin", true, body) }()
	<-entered

	// While the first request runs, the same person is refused.
	rec := env.assist(t, "admin", true, body)
	wantProblem(t, rec, http.StatusTooManyRequests, "problem.rate_limited")
	if got := rec.Header().Get("Retry-After"); got != "5" {
		t.Fatalf("Retry-After = %q", got)
	}
	close(release)
	if rec := <-first; rec.Code != http.StatusOK {
		t.Fatalf("first = %d %s", rec.Code, rec.Body)
	}
	// Once it is done, the next one runs.
	if rec := env.assist(t, "admin", true, body); rec.Code != http.StatusOK {
		t.Fatalf("after the first = %d %s", rec.Code, rec.Body)
	}

	var text bytes.Buffer
	if err := reg.WriteText(&text); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`meadowboard_assistant_requests_total{outcome="ok"} 2`,
		`meadowboard_rate_limited_total{limit="assistant"} 1`,
		`meadowboard_assistant_tool_calls_count 2`,
		`meadowboard_assistant_provider_seconds_count 2`,
	} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("metrics lack %s:\n%s", want, text.String())
		}
	}
	// One log line per request that reached the model, without its text.
	if n := strings.Count(logs.String(), `"msg":"assistant: request"`); n != 2 {
		t.Errorf("%d request log lines:\n%s", n, logs.String())
	}
	for _, leak := range []string{"furniture", "First."} {
		if strings.Contains(logs.String(), leak) {
			t.Errorf("the log holds %q", leak)
		}
	}
}

func TestRateLimits_AssistantBucket(t *testing.T) {
	rl := newRateLimiter(nil, RateLimits{Requests: 1, Mutations: 1, Assistant: 1})
	human, agent := Principal{Actor: store.Actor{Kind: "human"}}, Principal{Actor: store.Actor{Kind: "agent"}}
	for _, tc := range []struct {
		method, path string
		p            Principal
		want         []string
	}{
		{http.MethodPost, "/v1/assistant/setup", human, []string{"requests", "assistant"}},
		{http.MethodPost, "/v1/assistant/setup", agent, []string{"requests"}},
		{http.MethodGet, "/v1/assistant/setup", human, []string{"requests"}},
		{http.MethodPost, "/v1/mutations", human, []string{"requests", "mutations"}},
		{http.MethodGet, "/v1/items", human, []string{"requests"}},
	} {
		var got []string
		for _, l := range rl.forRequest(httptest.NewRequest(tc.method, tc.path, nil), tc.p) {
			got = append(got, l.name)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s %s as %s = %v, want %v", tc.method, tc.path, tc.p.Actor.Kind, got, tc.want)
		}
	}
}
