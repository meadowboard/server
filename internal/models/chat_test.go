package models

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// chatServer answers every request with status and answer, and records
// the last request's path, headers and JSON body.
type chatServer struct {
	*httptest.Server
	path   string
	header http.Header
	body   map[string]any
}

func newChatServer(t *testing.T, status int, answer string) *chatServer {
	t.Helper()
	s := &chatServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.path, s.header = r.URL.Path, r.Header.Clone()
		raw, _ := io.ReadAll(r.Body)
		s.body = nil
		_ = json.Unmarshal(raw, &s.body)
		if status == http.StatusTemporaryRedirect {
			http.Redirect(w, r, "/elsewhere", status)
			return
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(s.Close)
	return s
}

// conversation is a request with every kind of message: a user message,
// a tool round with two calls, one of which failed, and the next user
// message.
var conversation = ChatRequest{
	System: "You set up workspaces.",
	Messages: []ChatMessage{
		{Role: ChatUser, Text: "We are an agency."},
		{Role: ChatAssistant, Text: "Let me look.", ToolCalls: []ToolCall{
			{ID: "c1", Name: "get_config", Arguments: `{}`},
			{ID: "c2", Name: "list_playbooks", Arguments: `{"x":1}`},
		}},
		{Role: ChatToolResult, ToolCallID: "c1", Text: `{"projects":[]}`},
		{Role: ChatToolResult, ToolCallID: "c2", Text: "failed", IsError: true},
		{Role: ChatUser, Text: "Go on."},
	},
	Tools:     []ChatTool{{Name: "get_config", Description: "Read the config", InputSchema: json.RawMessage(`{"type":"object"}`)}, {Name: "list_playbooks"}},
	MaxTokens: 4096,
}

func TestChat_Encoding(t *testing.T) {
	t.Run("openai_compatible", func(t *testing.T) {
		s := newChatServer(t, 200, `{"choices":[{"finish_reason":"stop","message":{"content":"Done."}}]}`)
		p := Provider{Role: RoleChat, Kind: KindOpenAICompatible, BaseURL: s.URL + "/v1/", Model: "m", APIKey: "sk"}
		if _, err := (&Client{}).Chat(t.Context(), p, conversation); err != nil {
			t.Fatal(err)
		}
		if s.path != "/v1/chat/completions" || s.header.Get("Authorization") != "Bearer sk" {
			t.Fatalf("path %q, header %v", s.path, s.header)
		}
		want := map[string]any{
			"model": "m", "max_tokens": float64(4096),
			"messages": []any{
				map[string]any{"role": "system", "content": "You set up workspaces."},
				map[string]any{"role": "user", "content": "We are an agency."},
				map[string]any{"role": "assistant", "content": "Let me look.", "tool_calls": []any{
					map[string]any{"id": "c1", "type": "function", "function": map[string]any{"name": "get_config", "arguments": "{}"}},
					map[string]any{"id": "c2", "type": "function", "function": map[string]any{"name": "list_playbooks", "arguments": `{"x":1}`}},
				}},
				map[string]any{"role": "tool", "tool_call_id": "c1", "content": `{"projects":[]}`},
				map[string]any{"role": "tool", "tool_call_id": "c2", "content": "failed"},
				map[string]any{"role": "user", "content": "Go on."},
			},
			"tools": []any{
				map[string]any{"type": "function", "function": map[string]any{"name": "get_config", "description": "Read the config", "parameters": map[string]any{"type": "object"}}},
				map[string]any{"type": "function", "function": map[string]any{"name": "list_playbooks", "description": "", "parameters": map[string]any{"type": "object", "properties": map[string]any{}}}},
			},
		}
		if !reflect.DeepEqual(s.body, want) {
			got, _ := json.MarshalIndent(s.body, "", " ")
			t.Errorf("body = %s", got)
		}
	})
	t.Run("anthropic", func(t *testing.T) {
		s := newChatServer(t, 200, `{"stop_reason":"end_turn","content":[{"type":"text","text":"Done."}]}`)
		p := Provider{Role: RoleChat, Kind: KindAnthropic, BaseURL: s.URL, Model: "claude", APIKey: "ak"}
		if _, err := (&Client{}).Chat(t.Context(), p, conversation); err != nil {
			t.Fatal(err)
		}
		if s.path != "/v1/messages" || s.header.Get("x-api-key") != "ak" || s.header.Get("anthropic-version") != "2023-06-01" || s.header.Get("Authorization") != "" {
			t.Fatalf("path %q, header %v", s.path, s.header)
		}
		want := map[string]any{
			"model": "claude", "max_tokens": float64(4096), "system": "You set up workspaces.",
			"messages": []any{
				map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "We are an agency."}}},
				map[string]any{"role": "assistant", "content": []any{
					map[string]any{"type": "text", "text": "Let me look."},
					map[string]any{"type": "tool_use", "id": "c1", "name": "get_config", "input": map[string]any{}},
					map[string]any{"type": "tool_use", "id": "c2", "name": "list_playbooks", "input": map[string]any{"x": float64(1)}},
				}},
				map[string]any{"role": "user", "content": []any{
					map[string]any{"type": "tool_result", "tool_use_id": "c1", "content": `{"projects":[]}`},
					map[string]any{"type": "tool_result", "tool_use_id": "c2", "content": "failed", "is_error": true},
					map[string]any{"type": "text", "text": "Go on."},
				}},
			},
			"tools": []any{
				map[string]any{"name": "get_config", "description": "Read the config", "input_schema": map[string]any{"type": "object"}},
				map[string]any{"name": "list_playbooks", "description": "", "input_schema": map[string]any{"type": "object", "properties": map[string]any{}}},
			},
		}
		if !reflect.DeepEqual(s.body, want) {
			got, _ := json.MarshalIndent(s.body, "", " ")
			t.Errorf("body = %s", got)
		}
	})
	t.Run("no tools", func(t *testing.T) {
		for _, kind := range []string{KindOpenAICompatible, KindAnthropic} {
			s := newChatServer(t, 200, `{"choices":[{"message":{"content":"x"}}],"content":[{"type":"text","text":"x"}]}`)
			p := Provider{Role: RoleChat, Kind: kind, BaseURL: s.URL, Model: "m"}
			if _, err := (&Client{}).Chat(t.Context(), p, ChatRequest{Messages: []ChatMessage{{Role: ChatUser, Text: "hi"}}}); err != nil {
				t.Fatal(err)
			}
			if _, ok := s.body["tools"]; ok {
				t.Errorf("%s: tools sent without tools", kind)
			}
			if _, ok := s.body["system"]; ok {
				t.Errorf("%s: system sent without a system prompt", kind)
			}
		}
	})
}

func TestChat_Answers(t *testing.T) {
	tests := []struct {
		name   string
		kind   string
		answer string
		want   ChatResponse
	}{
		{"openai text", KindOpenAICompatible, `{"choices":[{"finish_reason":"stop","message":{"content":"Hello"}}]}`,
			ChatResponse{Text: "Hello", Stop: StopEnd}},
		{"openai calls", KindOpenAICompatible, `{"choices":[{"finish_reason":"tool_calls","message":{"content":null,"tool_calls":[
			{"id":"a","type":"function","function":{"name":"get_config","arguments":"{}"}},
			{"id":"b","type":"function","function":{"name":"render_playbook","arguments":"{\"playbookId\":"}}]}}]}`,
			ChatResponse{ToolCalls: []ToolCall{{ID: "a", Name: "get_config", Arguments: "{}"}, {ID: "b", Name: "render_playbook", Arguments: `{"playbookId":`}}, Stop: StopToolCalls}},
		{"openai cut text", KindOpenAICompatible, `{"choices":[{"finish_reason":"length","message":{"content":"Hel"}}]}`,
			ChatResponse{Text: "Hel", Stop: StopLength}},
		{"anthropic text", KindAnthropic, `{"stop_reason":"end_turn","content":[{"type":"text","text":"Hel"},{"type":"text","text":"lo"}]}`,
			ChatResponse{Text: "Hello", Stop: StopEnd}},
		{"anthropic calls", KindAnthropic, `{"stop_reason":"tool_use","content":[{"type":"text","text":"Looking."},
			{"type":"tool_use","id":"a","name":"get_config","input":{}},{"type":"tool_use","id":"b","name":"render_playbook","input":{"playbookId":"core.agency"}}]}`,
			ChatResponse{Text: "Looking.", ToolCalls: []ToolCall{{ID: "a", Name: "get_config", Arguments: "{}"}, {ID: "b", Name: "render_playbook", Arguments: `{"playbookId":"core.agency"}`}}, Stop: StopToolCalls}},
		{"anthropic cut text", KindAnthropic, `{"stop_reason":"max_tokens","content":[{"type":"text","text":"Hel"}]}`,
			ChatResponse{Text: "Hel", Stop: StopLength}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newChatServer(t, 200, tt.answer)
			got, err := (&Client{}).Chat(t.Context(), Provider{Role: RoleChat, Kind: tt.kind, BaseURL: s.URL, Model: "m"}, conversation)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestChat_Failures(t *testing.T) {
	const echoed = "provider-echo"
	tests := []struct {
		name       string
		kind       string
		status     int
		answer     string
		wantDetail string
	}{
		{"error status", KindOpenAICompatible, 401, `{"error":"` + echoed + `"}`, "HTTP 401"},
		{"anthropic error status", KindAnthropic, 529, `{"error":"` + echoed + `"}`, "HTTP 529"},
		{"redirect", KindOpenAICompatible, 307, "", "HTTP 307"},
		{"not json", KindOpenAICompatible, 200, echoed, "HTTP 200, unexpected answer"},
		{"no choices", KindOpenAICompatible, 200, `{"choices":[]}`, "HTTP 200, unexpected answer"},
		{"empty message", KindOpenAICompatible, 200, `{"choices":[{"message":{"content":""}}]}`, "HTTP 200, unexpected answer"},
		{"call without name", KindOpenAICompatible, 200, `{"choices":[{"message":{"tool_calls":[{"id":"a","function":{"arguments":"{}"}}]}}]}`, "HTTP 200, unexpected answer"},
		{"cut in a call", KindOpenAICompatible, 200, `{"choices":[{"finish_reason":"length","message":{"tool_calls":[{"id":"a","function":{"name":"x","arguments":"{"}}]}}]}`, "HTTP 200, unexpected answer"},
		{"anthropic no content", KindAnthropic, 200, `{"type":"error"}`, "HTTP 200, unexpected answer"},
		{"anthropic cut in a call", KindAnthropic, 200, `{"stop_reason":"max_tokens","content":[{"type":"tool_use","id":"a","name":"x","input":{}}]}`, "HTTP 200, unexpected answer"},
		{"too large", KindOpenAICompatible, 200, `{"choices":[{"message":{"content":"` + strings.Repeat("x", maxChatAnswer) + `"}}]}`, "HTTP 200, unexpected answer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newChatServer(t, tt.status, tt.answer)
			_, err := (&Client{}).Chat(t.Context(), Provider{Role: RoleChat, Kind: tt.kind, BaseURL: s.URL, Model: "m", APIKey: "sk-test"}, conversation)
			var ce *ChatError
			if !errors.As(err, &ce) || ce.Detail() != tt.wantDetail {
				t.Fatalf("err = %v, want detail %q", err, tt.wantDetail)
			}
			if strings.Contains(err.Error(), echoed) {
				t.Errorf("the error passes on the answer: %v", err)
			}
			if tt.status == 307 && s.path != "/chat/completions" {
				t.Errorf("the redirect was followed to %q", s.path)
			}
		})
	}
	t.Run("no answer", func(t *testing.T) {
		s := newChatServer(t, 200, "")
		s.Close()
		_, err := (&Client{}).Chat(t.Context(), Provider{Role: RoleChat, Kind: KindAnthropic, BaseURL: s.URL, Model: "m"}, conversation)
		var ce *ChatError
		if !errors.As(err, &ce) || ce.Detail() != "no answer" {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("embeddings provider", func(t *testing.T) {
		if _, err := (&Client{}).Chat(t.Context(), Provider{Role: RoleEmbeddings, Kind: KindOpenAICompatible}, conversation); err == nil {
			t.Fatal("an embeddings provider chatted")
		}
	})
}
