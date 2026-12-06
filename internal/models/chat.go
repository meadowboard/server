package models

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ChatTimeout bounds one chat completion with tools, which can take
// longer than a probe or an embedding (specs/model-providers.md).
const ChatTimeout = 60 * time.Second

// maxChatAnswer is the most of a chat answer that is read.
const maxChatAnswer = 4 << 20

// Roles of chat messages.
const (
	ChatUser       = "user"
	ChatAssistant  = "assistant"
	ChatToolResult = "tool"
)

// Stop reasons of a chat answer, the same for every kind of provider.
const (
	StopEnd       = "end"
	StopToolCalls = "tool_calls"
	StopLength    = "length"
)

// ChatMessage is one message of a conversation. A user message has Text.
// An assistant message has Text, ToolCalls or both. A tool message is the
// result of the assistant's call ToolCallID, with IsError when the tool
// failed.
type ChatMessage struct {
	Role       string
	Text       string
	ToolCalls  []ToolCall
	ToolCallID string
	IsError    bool
}

// ToolCall is a call of a tool the model asked for. Arguments is the
// model's JSON text, which may not be a valid JSON object.
type ToolCall struct {
	ID        string
	Name      string
	Arguments string
}

// ChatTool is a tool the model may call, with the JSON Schema of its
// arguments.
type ChatTool struct {
	Name        string
	Description string
	InputSchema json.RawMessage
}

// ChatRequest is one chat completion.
type ChatRequest struct {
	System    string
	Messages  []ChatMessage
	Tools     []ChatTool // none for a call in which the model can only answer
	MaxTokens int
}

// ChatResponse is the model's answer: text, tool calls or both, and why it
// stopped (StopEnd, StopToolCalls or StopLength).
type ChatResponse struct {
	Text      string
	ToolCalls []ToolCall
	Stop      string
}

// ChatError is a failed chat request. Status is the provider's HTTP
// status, or 0 when there was no answer. Its Detail never includes the
// provider's answer.
type ChatError = ProbeError

// Chat asks a chat provider for the next message of a conversation, with
// tools the model may call. A provider that answers with an unusable
// message, or stops for length in the middle of a tool call, is a
// ChatError with a 2xx status.
func (c *Client) Chat(ctx context.Context, p Provider, req ChatRequest) (ChatResponse, error) {
	if p.Role != RoleChat || !Supports(p.Kind, RoleChat) {
		return ChatResponse{}, fmt.Errorf("models: %s does not offer chat", p.Kind)
	}
	base := strings.TrimSuffix(p.BaseURL, "/")
	var url string
	var body any
	header := http.Header{}
	if p.Kind == KindAnthropic {
		url, body = base+"/v1/messages", anthropicRequest(p.Model, req)
		header.Set("anthropic-version", "2023-06-01")
		if p.APIKey != "" {
			header.Set("x-api-key", p.APIKey)
		}
	} else {
		url, body = base+"/chat/completions", openAIRequest(p.Model, req)
		if p.APIKey != "" {
			header.Set("Authorization", "Bearer "+p.APIKey)
		}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return ChatResponse{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, ChatTimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return ChatResponse{}, &ChatError{Err: err}
	}
	httpReq.Header = header
	httpReq.Header.Set("Content-Type", "application/json")
	client := c.HTTP
	if client == nil {
		client = NewHTTPClient()
		client.Timeout = ChatTimeout
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return ChatResponse{}, &ChatError{Err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxChatAnswer+1))
	if err != nil {
		return ChatResponse{}, &ChatError{Status: resp.StatusCode, Err: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return ChatResponse{}, &ChatError{Status: resp.StatusCode, Err: errors.New("unsuccessful status")}
	}
	if len(data) > maxChatAnswer {
		return ChatResponse{}, &ChatError{Status: resp.StatusCode, Err: errors.New("the answer is too large")}
	}
	var out ChatResponse
	if p.Kind == KindAnthropic {
		out, err = anthropicResponse(data)
	} else {
		out, err = openAIResponse(data)
	}
	if err == nil && out.Stop == StopLength && len(out.ToolCalls) > 0 {
		err = errors.New("the answer stopped in a tool call")
	}
	if err == nil && out.Text == "" && len(out.ToolCalls) == 0 {
		err = errors.New("the answer is empty")
	}
	if err != nil {
		return ChatResponse{}, &ChatError{Status: resp.StatusCode, Err: err}
	}
	return out, nil
}

// openAIRequest is the body of an OpenAI-style chat completion.
func openAIRequest(model string, req ChatRequest) map[string]any {
	msgs := []map[string]any{}
	if req.System != "" {
		msgs = append(msgs, map[string]any{"role": "system", "content": req.System})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case ChatToolResult:
			msgs = append(msgs, map[string]any{"role": "tool", "tool_call_id": m.ToolCallID, "content": m.Text})
		case ChatAssistant:
			msg := map[string]any{"role": "assistant", "content": m.Text}
			if len(m.ToolCalls) > 0 {
				calls := make([]map[string]any, len(m.ToolCalls))
				for i, tc := range m.ToolCalls {
					calls[i] = map[string]any{"id": tc.ID, "type": "function", "function": map[string]any{"name": tc.Name, "arguments": tc.Arguments}}
				}
				msg["tool_calls"] = calls
				if m.Text == "" {
					msg["content"] = nil
				}
			}
			msgs = append(msgs, msg)
		default:
			msgs = append(msgs, map[string]any{"role": "user", "content": m.Text})
		}
	}
	body := map[string]any{"model": model, "messages": msgs}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, len(req.Tools))
		for i, t := range req.Tools {
			tools[i] = map[string]any{"type": "function", "function": map[string]any{"name": t.Name, "description": t.Description, "parameters": schemaOrEmpty(t.InputSchema)}}
		}
		body["tools"] = tools
	}
	return body
}

func openAIResponse(data []byte) (ChatResponse, error) {
	var r struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content   *string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &r); err != nil || len(r.Choices) == 0 {
		return ChatResponse{}, errors.New("the answer has no message")
	}
	c := r.Choices[0]
	var out ChatResponse
	if c.Message.Content != nil {
		out.Text = *c.Message.Content
	}
	for _, tc := range c.Message.ToolCalls {
		if tc.ID == "" || tc.Function.Name == "" {
			return ChatResponse{}, errors.New("a tool call has no id or name")
		}
		out.ToolCalls = append(out.ToolCalls, ToolCall{ID: tc.ID, Name: tc.Function.Name, Arguments: tc.Function.Arguments})
	}
	switch {
	case c.FinishReason == "length":
		out.Stop = StopLength
	case len(out.ToolCalls) > 0:
		out.Stop = StopToolCalls
	default:
		out.Stop = StopEnd
	}
	return out, nil
}

// anthropicRequest is the body of an Anthropic Messages API request. It
// joins consecutive messages that become the same role, since the API
// wants user and assistant turns to alternate, and sends tool results as
// tool_result blocks of a user turn.
func anthropicRequest(model string, req ChatRequest) map[string]any {
	type turn struct {
		role   string
		blocks []map[string]any
	}
	var turns []turn
	add := func(role string, blocks ...map[string]any) {
		if len(blocks) == 0 {
			return
		}
		if n := len(turns); n > 0 && turns[n-1].role == role {
			turns[n-1].blocks = append(turns[n-1].blocks, blocks...)
			return
		}
		turns = append(turns, turn{role, blocks})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case ChatToolResult:
			block := map[string]any{"type": "tool_result", "tool_use_id": m.ToolCallID, "content": m.Text}
			if m.IsError {
				block["is_error"] = true
			}
			add("user", block)
		case ChatAssistant:
			var blocks []map[string]any
			if m.Text != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Text})
			}
			for _, tc := range m.ToolCalls {
				var input any = map[string]any{}
				if json.Valid([]byte(tc.Arguments)) {
					var v any
					_ = json.Unmarshal([]byte(tc.Arguments), &v)
					if obj, ok := v.(map[string]any); ok {
						input = obj
					}
				}
				blocks = append(blocks, map[string]any{"type": "tool_use", "id": tc.ID, "name": tc.Name, "input": input})
			}
			add("assistant", blocks...)
		default:
			add("user", map[string]any{"type": "text", "text": m.Text})
		}
	}
	msgs := make([]map[string]any, len(turns))
	for i, t := range turns {
		msgs[i] = map[string]any{"role": t.role, "content": t.blocks}
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	body := map[string]any{"model": model, "max_tokens": maxTokens, "messages": msgs}
	if req.System != "" {
		body["system"] = req.System
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, len(req.Tools))
		for i, t := range req.Tools {
			tools[i] = map[string]any{"name": t.Name, "description": t.Description, "input_schema": schemaOrEmpty(t.InputSchema)}
		}
		body["tools"] = tools
	}
	return body
}

func anthropicResponse(data []byte) (ChatResponse, error) {
	var r struct {
		StopReason string `json:"stop_reason"`
		Content    []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
	}
	if err := json.Unmarshal(data, &r); err != nil || r.Content == nil {
		return ChatResponse{}, errors.New("the answer has no message")
	}
	var out ChatResponse
	var text []string
	for _, b := range r.Content {
		switch b.Type {
		case "text":
			text = append(text, b.Text)
		case "tool_use":
			if b.ID == "" || b.Name == "" {
				return ChatResponse{}, errors.New("a tool call has no id or name")
			}
			args := string(b.Input)
			if args == "" {
				args = "{}"
			}
			out.ToolCalls = append(out.ToolCalls, ToolCall{ID: b.ID, Name: b.Name, Arguments: args})
		}
	}
	out.Text = strings.Join(text, "")
	switch {
	case r.StopReason == "max_tokens":
		out.Stop = StopLength
	case len(out.ToolCalls) > 0:
		out.Stop = StopToolCalls
	default:
		out.Stop = StopEnd
	}
	return out, nil
}

// schemaOrEmpty returns a tool's argument schema, or an empty object
// schema for a tool without one.
func schemaOrEmpty(s json.RawMessage) json.RawMessage {
	if len(s) == 0 {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return s
}
