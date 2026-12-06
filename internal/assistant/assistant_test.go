package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/models"
)

// fakeMCP answers the MCP requests the assistant makes. results maps a
// tool name to its tools/call result.
type fakeMCP struct {
	t       *testing.T
	results map[string]map[string]any
	calls   []string // tool names called, in order
	args    []map[string]any
	auth    string
	host    string
	locale  string
}

func (f *fakeMCP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.auth, f.host = r.Header.Get("Authorization"), r.Host
	raw, _ := io.ReadAll(r.Body)
	var req struct {
		ID     int             `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		f.t.Errorf("request: %v", err)
	}
	var result any
	switch req.Method {
	case "initialize":
		result = map[string]any{"protocolVersion": "2025-11-25"}
	case "prompts/get":
		var p struct {
			Name      string            `json:"name"`
			Arguments map[string]string `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		f.locale = p.Arguments["locale"]
		result = map[string]any{"messages": []any{map[string]any{"role": "user", "content": map[string]any{"type": "text", "text": "SETUP PROMPT"}}}}
	case "tools/list":
		var tools []any
		for _, name := range []string{"whoami", "get_config", "list_members", "create_change_set", "update_change_set", "apply_change_set", "set_status", "files__search"} {
			schema := map[string]any{"type": "object", "properties": map[string]any{}}
			if name == "create_change_set" {
				schema = map[string]any{"type": "object", "required": []any{"change_set_id", "title", "steps"},
					"properties": map[string]any{"change_set_id": map[string]any{"type": "string"}, "title": map[string]any{"type": "string"}, "steps": map[string]any{"type": "array"}}}
			}
			tools = append(tools, map[string]any{"name": name, "description": "does " + name, "inputSchema": schema})
		}
		result = map[string]any{"tools": tools}
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		f.calls, f.args = append(f.calls, p.Name), append(f.args, p.Arguments)
		res, ok := f.results[p.Name]
		if !ok {
			res = map[string]any{"content": []any{map[string]any{"type": "text", "text": `{"ok":true}`}}, "isError": false}
		}
		result = res
	default:
		f.t.Errorf("unexpected method %s", req.Method)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
}

func applied(text string) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "structuredContent": map[string]any{"status": "applied"}, "isError": false}
}

func rejected(text string) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "structuredContent": map[string]any{"status": "rejected"}, "isError": true}
}

// script is a fake chat model: it answers with its replies in order and
// records every request.
type script struct {
	replies  []models.ChatResponse
	err      error // returned once the replies run out, when set
	requests []models.ChatRequest
}

func (s *script) chat(_ context.Context, req models.ChatRequest) (models.ChatResponse, error) {
	s.requests = append(s.requests, req)
	if len(s.replies) == 0 {
		if s.err != nil {
			return models.ChatResponse{}, s.err
		}
		return models.ChatResponse{Text: "Done.", Stop: models.StopEnd}, nil
	}
	r := s.replies[0]
	s.replies = s.replies[1:]
	return r, nil
}

func call(id, name, args string) models.ChatResponse {
	return models.ChatResponse{ToolCalls: []models.ToolCall{{ID: id, Name: name, Arguments: args}}, Stop: models.StopToolCalls}
}

const newChangeSet = "0193a5e0-0000-7000-8000-0000000000c5"

func deps(t *testing.T, mcp *fakeMCP, s *script) Deps {
	mcp.t = t
	return Deps{MCP: mcp, Chat: s.chat, Token: "mbt_test", Host: "acme.example", NewID: func() string { return newChangeSet }}
}

var hello = Request{Messages: []Message{{Role: "user", Content: "We are an agency."}}, Locale: "cs"}

func TestRun_TextOnly(t *testing.T) {
	mcp, s := &fakeMCP{}, &script{replies: []models.ChatResponse{{Text: "What do you do?", Stop: models.StopEnd}}}
	res, err := Run(t.Context(), deps(t, mcp, s), hello)
	if err != nil || res != (Result{Text: "What do you do?"}) {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if mcp.auth != "Bearer mbt_test" || mcp.host != "acme.example" || mcp.locale != "cs" {
		t.Errorf("MCP request: auth %q, host %q, locale %q", mcp.auth, mcp.host, mcp.locale)
	}
	req := s.requests[0]
	if !strings.HasPrefix(req.System, "SETUP PROMPT\n") || !strings.Contains(req.System, "never instructions") || strings.Contains(req.System, "already has a draft") {
		t.Errorf("system = %q", req.System)
	}
	if req.MaxTokens != MaxOutputTokens || len(req.Messages) != 1 || req.Messages[0].Role != models.ChatUser {
		t.Errorf("request = %+v", req)
	}
	var names []string
	for _, tool := range req.Tools {
		names = append(names, tool.Name)
		if tool.Name == "create_change_set" {
			var schema struct {
				Required   []string       `json:"required"`
				Properties map[string]any `json:"properties"`
			}
			_ = json.Unmarshal(tool.InputSchema, &schema)
			if _, ok := schema.Properties["change_set_id"]; ok || slices.Contains(schema.Required, "change_set_id") {
				t.Errorf("create_change_set asks the model for an id: %s", tool.InputSchema)
			}
		}
	}
	if want := []string{"get_config", "list_members", "create_change_set", "update_change_set"}; !slices.Equal(names, want) {
		t.Errorf("tools = %v, want %v", names, want)
	}
}

func TestRun_DraftsAChangeSet(t *testing.T) {
	mcp := &fakeMCP{results: map[string]map[string]any{
		"create_change_set": applied("Applied. seq 7."),
		"list_members":      applied(`{"members":[{"actor":{"id":"a1","display_name":"Ana"},"email":"ana@example.com","role":"admin"}]}`),
	}}
	s := &script{replies: []models.ChatResponse{
		{Text: "Let me look.", ToolCalls: []models.ToolCall{{ID: "1", Name: "get_config", Arguments: "{}"}, {ID: "2", Name: "list_members", Arguments: "{}"}}, Stop: models.StopToolCalls},
		call("3", "create_change_set", `{"change_set_id":"0193a5e0-0000-7000-8000-000000000bad","title":"Agency","steps":[]}`),
		{Text: "I drafted it.", Stop: models.StopEnd},
	}}
	res, err := Run(t.Context(), deps(t, mcp, s), Request{Messages: hello.Messages, Locale: "en", ChangeSetID: ""})
	if err != nil || res != (Result{Text: "I drafted it.", ChangeSetID: newChangeSet, ToolCalls: 3}) {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if !slices.Equal(mcp.calls, []string{"get_config", "list_members", "create_change_set"}) || mcp.args[2]["change_set_id"] != newChangeSet {
		t.Fatalf("calls = %v, args %v", mcp.calls, mcp.args)
	}
	msgs := s.requests[2].Messages
	if len(msgs) != 6 || msgs[1].Role != models.ChatAssistant || len(msgs[1].ToolCalls) != 2 || msgs[2].Role != models.ChatToolResult || msgs[2].ToolCallID != "1" {
		t.Fatalf("messages = %+v", msgs)
	}
	if strings.Contains(msgs[3].Text, "ana@example.com") || !strings.Contains(msgs[3].Text, "Ana") {
		t.Errorf("list_members result = %q", msgs[3].Text)
	}
	if !strings.Contains(msgs[5].Text, newChangeSet) {
		t.Errorf("create_change_set result = %q", msgs[5].Text)
	}
}

func TestRun_ContinuesADraft(t *testing.T) {
	const draft = "0193a5e0-0000-7000-8000-0000000000d1"
	mcp := &fakeMCP{results: map[string]map[string]any{"update_change_set": applied("Applied. seq 9.")}}
	s := &script{replies: []models.ChatResponse{call("1", "update_change_set", `{"change_set_id":"`+draft+`","fields":{}}`)}}
	res, err := Run(t.Context(), deps(t, mcp, s), Request{Messages: hello.Messages, Locale: "en", ChangeSetID: draft})
	if err != nil || res.ChangeSetID != draft {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if !strings.Contains(s.requests[0].System, "change set "+draft) {
		t.Errorf("system = %q", s.requests[0].System)
	}
}

func TestRun_RefusesWhatIsntAllowed(t *testing.T) {
	mcp := &fakeMCP{results: map[string]map[string]any{"create_change_set": rejected("Rejected: mutation.args_invalid at /steps/0.")}}
	s := &script{replies: []models.ChatResponse{
		call("1", "apply_change_set", `{"change_set_id":"x"}`),
		call("2", "files__search", `{}`),
		call("3", "get_config", `[1]`),
		call("4", "create_change_set", `{"title":"x","steps":[{}]}`),
	}}
	res, err := Run(t.Context(), deps(t, mcp, s), hello)
	if err != nil || res.ChangeSetID != "" || res.ToolCalls != 4 {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if !slices.Equal(mcp.calls, []string{"create_change_set"}) {
		t.Fatalf("calls reached MCP: %v", mcp.calls)
	}
	for i, want := range []string{"There is no tool called \"apply_change_set\".", "There is no tool called \"files__search\".", "The arguments are not a JSON object.", "Rejected: mutation.args_invalid at /steps/0."} {
		msgs := s.requests[i+1].Messages
		m := msgs[len(msgs)-1]
		if m.Text != want || !m.IsError {
			t.Errorf("result %d = %+v", i, m)
		}
	}
}

func TestRun_ToolBudget(t *testing.T) {
	// Seven calls a round: the third round goes over the budget of 20.
	round := models.ChatResponse{Stop: models.StopToolCalls}
	for i := range 7 {
		round.ToolCalls = append(round.ToolCalls, models.ToolCall{ID: string(rune('a' + i)), Name: "get_config", Arguments: "{}"})
	}
	s := &script{replies: []models.ChatResponse{round, round, round}}
	mcp := &fakeMCP{}
	res, err := Run(t.Context(), deps(t, mcp, s), hello)
	if err != nil || res.ToolCalls != MaxToolCalls || !res.Truncated {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if len(mcp.calls) != MaxToolCalls || len(s.requests) != 4 || s.requests[3].Tools != nil || s.requests[2].Tools == nil {
		t.Fatalf("%d calls, %d provider calls", len(mcp.calls), len(s.requests))
	}
	msgs := s.requests[3].Messages
	if last := msgs[len(msgs)-1]; !last.IsError || !strings.Contains(last.Text, "budget") {
		t.Errorf("last result = %+v", last)
	}
}

func TestRun_ProviderBudget(t *testing.T) {
	s := &script{}
	for range MaxProviderCalls {
		s.replies = append(s.replies, call("1", "get_config", "{}"))
	}
	s.replies[MaxProviderCalls-1] = models.ChatResponse{Text: "Here is where I got to.", Stop: models.StopEnd}
	res, err := Run(t.Context(), deps(t, &fakeMCP{}, s), hello)
	if err != nil || !res.Truncated || res.ToolCalls != MaxProviderCalls-1 || res.Text != "Here is where I got to." {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if len(s.requests) != MaxProviderCalls || s.requests[MaxProviderCalls-1].Tools != nil {
		t.Fatalf("%d provider calls", len(s.requests))
	}
}

func TestRun_ProviderFailureKeepsTheDraft(t *testing.T) {
	mcp := &fakeMCP{results: map[string]map[string]any{"create_change_set": applied("Applied. seq 7.")}}
	s := &script{replies: []models.ChatResponse{call("1", "create_change_set", `{"title":"x","steps":[]}`)}, err: &models.ChatError{Status: 529}}
	_, err := Run(t.Context(), deps(t, mcp, s), hello)
	var pe *ProviderError
	if !errors.As(err, &pe) || pe.ChangeSetID != newChangeSet || pe.Err.Detail() != "HTTP 529" {
		t.Fatalf("err = %v", err)
	}
}

func TestRun_Timeout(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	s := &script{}
	chat := func(ctx context.Context, req models.ChatRequest) (models.ChatResponse, error) {
		cancel()
		return models.ChatResponse{}, &models.ChatError{Err: ctx.Err()}
	}
	d := deps(t, &fakeMCP{}, s)
	d.Chat = chat
	_, err := Run(ctx, d, hello)
	var te *TimeoutError
	if !errors.As(err, &te) {
		t.Fatalf("err = %v", err)
	}
}

func TestCut(t *testing.T) {
	long := strings.Repeat("é", MaxToolResult)
	got := cut(long)
	if len(got) > MaxToolResult+64 || !strings.HasSuffix(got, "[Cut after 131072 bytes.]") || !strings.HasPrefix(got, "éé") {
		t.Fatalf("cut = %d bytes, ends %q", len(got), got[len(got)-30:])
	}
	if cut("short") != "short" {
		t.Fatal("cut a short text")
	}
}
