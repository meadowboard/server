package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	server "github.com/meadowboard/server"
	"github.com/meadowboard/server/internal/mcp"
)

type mcpEnv struct {
	*proposalsEnv
	mcp http.Handler
}

func newMCPEnv(t *testing.T) *mcpEnv {
	t.Helper()
	env := &mcpEnv{proposalsEnv: newProposalsEnv(t)}
	s, err := mcp.New(env.api, server.OpenAPI, "test")
	if err != nil {
		t.Fatal(err)
	}
	env.mcp = s
	return env
}

type rpcResult struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code int `json:"code"`
	} `json:"error"`
}

func (e *mcpEnv) post(token string, body any, header ...string) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	e.mcp.ServeHTTP(rec, req)
	return rec
}

func (e *mcpEnv) rpc(t *testing.T, token, method string, params any) rpcResult {
	t.Helper()
	rec := e.post(token, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: status %d: %s", method, rec.Code, rec.Body)
	}
	var res rpcResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return res
}

type toolCallResult struct {
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
	Structured map[string]any `json:"structuredContent"`
	IsError    bool           `json:"isError"`
}

func (e *mcpEnv) call(t *testing.T, token, tool string, args map[string]any) toolCallResult {
	t.Helper()
	res := e.rpc(t, token, "tools/call", map[string]any{"name": tool, "arguments": args})
	if res.Error != nil {
		t.Fatalf("%s: error %d", tool, res.Error.Code)
	}
	var out toolCallResult
	if err := json.Unmarshal(res.Result, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMCP_InitializeAndListTools(t *testing.T) {
	env := newMCPEnv(t)
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools struct {
				ListChanged bool `json:"listChanged"`
			} `json:"tools"`
		} `json:"capabilities"`
	}
	for version, want := range map[string]string{"2025-06-18": "2025-06-18", "1999-01-01": "2025-11-25"} {
		res := env.rpc(t, env.agent, "initialize", map[string]any{"protocolVersion": version, "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}})
		if err := json.Unmarshal(res.Result, &init); err != nil || init.ProtocolVersion != want || !init.Capabilities.Tools.ListChanged {
			t.Fatalf("initialize %s = %s", version, res.Result)
		}
	}
	if rec := env.post(env.agent, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); rec.Code != http.StatusAccepted {
		t.Fatalf("notification: status %d", rec.Code)
	}

	var list struct {
		Tools []struct {
			Name        string         `json:"name"`
			Annotations map[string]any `json:"annotations"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(env.rpc(t, env.agent, "tools/list", nil).Result, &list); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
		if tool.Name == "delete_item" && tool.Annotations["destructiveHint"] != true {
			t.Errorf("delete_item annotations = %v", tool.Annotations)
		}
	}
	for _, want := range []string{"whoami", "get_item", "search_items", "set_status", "create_item", "delete_item"} {
		if !slices.Contains(names, want) {
			t.Errorf("tools/list lacks %s: %v", want, names)
		}
	}
	// Human-only mutations and mutations the token has no scope for are
	// not listed.
	for _, hidden := range []string{"create_agent", "approve_proposal", "reject_proposal", "create_project", "create_automation", "update_automation", "delete_automation"} {
		if slices.Contains(names, hidden) {
			t.Errorf("tools/list shows %s", hidden)
		}
	}
	if res := env.rpc(t, env.agent, "tools/call", map[string]any{"name": "approve_proposal", "arguments": map[string]any{}}); res.Error == nil {
		t.Error("an agent called a human-only tool")
	}
}

func TestMCP_ToolCallsUseThePublicAPI(t *testing.T) {
	env := newMCPEnv(t)
	got := env.call(t, env.agent, "get_item", map[string]any{"itemId": item1})
	if got.IsError || got.Structured["item"] == nil {
		t.Fatalf("get_item = %+v", got)
	}
	if got := env.call(t, env.agent, "get_item", map[string]any{"itemId": item2}); !got.IsError || got.Structured != nil || !strings.Contains(got.Content[0].Text, "item.not_found") {
		t.Fatalf("missing item = %+v", got)
	}
	if got := env.call(t, env.agent, "get_item", map[string]any{}); !got.IsError || !strings.Contains(got.Content[0].Text, "mutation.args_invalid") {
		t.Fatalf("no itemId = %+v", got)
	}
	if got := env.call(t, env.agent, "search_items", map[string]any{"q": "x", "limit": 5}); got.IsError {
		t.Fatalf("search_items = %+v", got)
	}

	// The agent is below the autonomy level, so the change is proposed.
	res := env.call(t, env.agent, "set_status", map[string]any{"item_id": item1, "status_id": env.statuses["done"], "base_item_version": 1,
		"evidence": map[string]any{"links": []any{}}})
	if res.IsError || res.Structured["status"] != "proposed" || !strings.HasPrefix(res.Content[0].Text, "Proposed for review as proposal ") {
		t.Fatalf("set_status = %+v", res)
	}
	p := env.proposal(t, res.Structured["proposal_id"].(string))
	if p.ProposerID != testAgentID || p.OnBehalfOfID != testHumanID {
		t.Fatalf("proposal = %+v, want it made by the agent for the human", p)
	}
	env.setAutonomy(t, "auto")
	res = env.call(t, env.agent, "update_item_fields", map[string]any{"item_id": item1, "fields": map[string]any{"title": "Renamed by MCP"}, "client_mutation_id": mutationID(700)})
	if res.IsError || res.Structured["status"] != "applied" || !strings.HasPrefix(res.Content[0].Text, "Applied. seq ") {
		t.Fatalf("update_item_fields = %+v", res)
	}
	if again := env.call(t, env.agent, "update_item_fields", map[string]any{"item_id": item1, "fields": map[string]any{"title": "Renamed by MCP"}, "client_mutation_id": mutationID(700)}); again.Structured["seq"] != res.Structured["seq"] {
		t.Fatalf("retry = %+v, want the original result", again)
	}
	if got := env.item(t, item1).Item.Title; got != "Renamed by MCP" {
		t.Fatalf("title = %q", got)
	}
	if bad := env.call(t, env.agent, "set_status", map[string]any{"item_id": item1, "nonsense": true}); !bad.IsError || bad.Structured["reason_key"] != "mutation.args_invalid" {
		t.Fatalf("invalid args = %+v", bad)
	}
}

func TestMCP_FillsInTheIDOfWhatAMutationCreates(t *testing.T) {
	env := newMCPEnv(t)
	env.setAutonomy(t, "auto")
	var list struct {
		Tools []struct {
			Name        string         `json:"name"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(env.rpc(t, env.agent, "tools/list", nil).Result, &list); err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name != "create_item" {
			continue
		}
		required, _ := tool.InputSchema["required"].([]any)
		if slices.Contains(required, any("item_id")) || !slices.Contains(required, any("title")) {
			t.Errorf("create_item requires %v, want item_id left optional", required)
		}
	}

	// Left out, the id is generated and named in the result.
	res := env.call(t, env.agent, "create_item", map[string]any{"project_id": newProject, "title": "Made by MCP"})
	text := res.Content[0].Text
	i := strings.Index(text, "New item_id ")
	if res.IsError || res.Structured["status"] != "applied" || i < 0 {
		t.Fatalf("create_item = %+v", res)
	}
	id := strings.TrimSuffix(text[i+len("New item_id "):], ".")
	if parsed, err := uuid.Parse(id); err != nil || parsed.Version() != 7 {
		t.Fatalf("new item_id %q is not a UUIDv7", id)
	}
	if got := env.item(t, id).Item.Title; got != "Made by MCP" {
		t.Fatalf("title = %q", got)
	}
	// The model can use it straight away.
	if got := env.call(t, env.agent, "add_criterion", map[string]any{"item_id": id, "text": "It works"}); got.IsError || !strings.Contains(got.Content[0].Text, "New criterion_id ") {
		t.Fatalf("add_criterion = %+v", got)
	}

	// Given, it is kept.
	res = env.call(t, env.agent, "create_item", map[string]any{"item_id": item2, "project_id": newProject, "title": "Given id"})
	if res.IsError || !strings.HasSuffix(res.Content[0].Text, "New item_id "+item2+".") {
		t.Fatalf("create_item with item_id = %+v", res)
	}
	if bad := env.call(t, env.agent, "create_item", map[string]any{"item_id": 7, "project_id": newProject, "title": "x"}); !bad.IsError || bad.Structured["reason_key"] != "mutation.args_invalid" {
		t.Fatalf("numeric item_id = %+v", bad)
	}
}

func TestMCP_Transport(t *testing.T) {
	env := newMCPEnv(t)
	ping := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}
	if rec := env.post("", ping); rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") == "" {
		t.Errorf("no token: %d", rec.Code)
	}
	if rec := env.post("mbat_not-a-token", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}); rec.Code != http.StatusUnauthorized {
		t.Errorf("bad token: %d", rec.Code)
	}
	if rec := env.post(env.agent, ping, "Origin", "https://evil.example"); rec.Code != http.StatusForbidden {
		t.Errorf("foreign origin: %d", rec.Code)
	}
	if rec := env.post(env.agent, ping, "MCP-Protocol-Version", "1999-01-01"); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown protocol version: %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	rec := httptest.NewRecorder()
	env.mcp.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", rec.Code)
	}
	if res := env.rpc(t, env.agent, "no/such/method", nil); res.Error == nil || res.Error.Code != -32601 {
		t.Errorf("unknown method = %+v", res)
	}
	if res := env.rpc(t, env.agent, "tools/call", map[string]any{"name": "no_such_tool"}); res.Error == nil || res.Error.Code != -32602 {
		t.Errorf("unknown tool = %+v", res)
	}
	if res := env.rpc(t, env.agent, "ping", nil); res.Error != nil || string(res.Result) != "{}" {
		t.Errorf("ping = %s", res.Result)
	}
}

func TestMCP_ReviewStuckWorkPrompt(t *testing.T) {
	env := newMCPEnv(t)
	// get returns the prompt's text, or the JSON-RPC error code (0 for none).
	get := func(args map[string]string) (string, int) {
		t.Helper()
		res := env.rpc(t, env.agent, "prompts/get", map[string]any{"name": "review_stuck_work", "arguments": args})
		if res.Error != nil {
			return "", res.Error.Code
		}
		var got struct {
			Messages []struct {
				Role    string `json:"role"`
				Content struct {
					Type, Text string
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(res.Result, &got); err != nil || len(got.Messages) != 1 || got.Messages[0].Role != "user" {
			t.Fatalf("prompts/get = %s", res.Result)
		}
		return got.Messages[0].Content.Text, 0
	}

	text, code := get(nil)
	if code != 0 || !strings.Contains(text, `"@now-7d"`) || strings.Contains(text, "{{") {
		t.Fatalf("default prompt = %d %s", code, text)
	}
	// Every tool the prompt names is a tool the server has.
	for _, tool := range []string{"query_items", "list_projects", "get_item", "get_item_timeline", "list_comments", "list_proposals"} {
		if !strings.Contains(text, "`"+tool+"`") {
			t.Errorf("prompt doesn't name %s", tool)
		}
		if env.rpc(t, env.agent, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{}}).Error != nil {
			t.Errorf("%s is not a tool", tool)
		}
	}
	// The filter the prompt gives is one the server accepts.
	filter := map[string]any{"all": []any{
		map[string]any{"field": "status_category", "op": "in", "value": []any{"in_progress", "review"}},
		map[string]any{"field": "status_changed_at", "op": "before", "value": "@now-14d"},
	}}
	if got := env.call(t, env.agent, "query_items", map[string]any{"filter": filter, "order_by": map[string]any{"field": "status_changed_at", "direction": "asc"}}); got.IsError {
		t.Errorf("query_items with the prompt's filter = %+v", got)
	}

	text, code = get(map[string]string{"days": "14", "project": "WEB", "locale": "de"})
	if code != 0 || !strings.Contains(text, `"@now-14d"`) || !strings.Contains(text, "more than 14 days") ||
		!strings.Contains(text, "```\nWEB\n```") || !strings.Contains(text, "```\nde\n```") {
		t.Errorf("prompt with arguments = %d %s", code, text)
	}

	for _, args := range []map[string]string{
		{"days": "0"},
		{"days": "3651"},
		{"days": "a week"},
		{"about": "x"},
		{"project": strings.Repeat("x", 4001)},
	} {
		if _, code := get(args); code != -32602 {
			t.Errorf("prompts/get %v = %d", args, code)
		}
	}
}

func TestMCP_PlanCyclePrompt(t *testing.T) {
	env := newMCPEnv(t)
	// get returns the prompt's text, or the JSON-RPC error code (0 for none).
	get := func(args map[string]string) (string, int) {
		t.Helper()
		res := env.rpc(t, env.agent, "prompts/get", map[string]any{"name": "plan_cycle", "arguments": args})
		if res.Error != nil {
			return "", res.Error.Code
		}
		var got struct {
			Messages []struct {
				Role    string `json:"role"`
				Content struct {
					Type, Text string
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(res.Result, &got); err != nil || len(got.Messages) != 1 || got.Messages[0].Role != "user" {
			t.Fatalf("prompts/get = %s", res.Result)
		}
		return got.Messages[0].Content.Text, 0
	}

	text, code := get(map[string]string{"project": "WEB", "cycle": "Sprint ``` 4", "locale": "cs"})
	if code != 0 || !strings.Contains(text, "```\nWEB\n```") || !strings.Contains(text, "````\nSprint ``` 4\n````") || !strings.Contains(text, "```\ncs\n```") {
		t.Fatalf("prompt = %d %s", code, text)
	}
	// Every tool the prompt names is a tool the server has.
	for _, tool := range []string{"list_projects", "get_project", "query_items", "update_item_fields"} {
		if !strings.Contains(text, "`"+tool+"`") {
			t.Errorf("prompt doesn't name %s", tool)
		}
		if env.rpc(t, env.agent, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{}}).Error != nil {
			t.Errorf("%s is not a tool", tool)
		}
	}
	// The filters the prompt gives are ones the server accepts.
	cycle := "0190f3a4-0000-7000-8000-000000000001"
	for _, filter := range []map[string]any{
		{"all": []any{
			map[string]any{"field": "cycle", "op": "in", "value": []any{cycle}},
			map[string]any{"field": "status_category", "op": "in", "value": []any{"done"}},
		}},
		{"all": []any{
			map[string]any{"field": "cycle", "op": "in", "value": []any{cycle}},
			map[string]any{"field": "status_category", "op": "not_in", "value": []any{"done", "cancelled"}},
		}},
		{"all": []any{map[string]any{"field": "cycle", "op": "in", "value": []any{nil}}}},
	} {
		if got := env.call(t, env.agent, "query_items", map[string]any{"filter": filter, "order_by": map[string]any{"field": "priority", "direction": "asc"}}); got.IsError {
			t.Errorf("query_items with %v = %+v", filter, got)
		}
	}

	for _, args := range []map[string]string{
		nil,
		{"project": "  "},
		{"project": "WEB", "days": "7"},
		{"project": "WEB", "cycle": strings.Repeat("x", 4001)},
	} {
		if _, code := get(args); code != -32602 {
			t.Errorf("prompts/get %v = %d", args, code)
		}
	}
}

func TestMCP_ReviewCyclePrompt(t *testing.T) {
	env := newMCPEnv(t)
	// get returns the prompt's text, or the JSON-RPC error code (0 for none).
	get := func(args map[string]string) (string, int) {
		t.Helper()
		res := env.rpc(t, env.agent, "prompts/get", map[string]any{"name": "review_cycle", "arguments": args})
		if res.Error != nil {
			return "", res.Error.Code
		}
		var got struct {
			Messages []struct {
				Role    string `json:"role"`
				Content struct {
					Type, Text string
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(res.Result, &got); err != nil || len(got.Messages) != 1 || got.Messages[0].Role != "user" {
			t.Fatalf("prompts/get = %s", res.Result)
		}
		return got.Messages[0].Content.Text, 0
	}

	text, code := get(map[string]string{"project": "WEB", "cycle": "Sprint ``` 4", "locale": "cs"})
	if code != 0 || !strings.Contains(text, "review a cycle") || !strings.Contains(text, "```\nWEB\n```") || !strings.Contains(text, "Review the cycle with this name") || !strings.Contains(text, "````\nSprint ``` 4\n````") || !strings.Contains(text, "```\ncs\n```") {
		t.Fatalf("prompt = %d %s", code, text)
	}
	// Every tool the prompt names is a tool the server has.
	for _, tool := range []string{"list_projects", "get_project", "query_items", "get_item", "get_item_timeline", "update_item_fields"} {
		if !strings.Contains(text, "`"+tool+"`") {
			t.Errorf("prompt doesn't name %s", tool)
		}
		if env.rpc(t, env.agent, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{}}).Error != nil {
			t.Errorf("%s is not a tool", tool)
		}
	}
	// The filters the prompt gives are ones the server accepts.
	cycle := "0190f3a4-0000-7000-8000-000000000001"
	for _, filter := range []map[string]any{
		{"all": []any{
			map[string]any{"field": "cycle", "op": "in", "value": []any{cycle}},
			map[string]any{"field": "status_category", "op": "in", "value": []any{"done"}},
		}},
		{"all": []any{
			map[string]any{"field": "cycle", "op": "in", "value": []any{cycle}},
			map[string]any{"field": "status_category", "op": "not_in", "value": []any{"done", "cancelled"}},
		}},
	} {
		if got := env.call(t, env.agent, "query_items", map[string]any{"filter": filter, "order_by": map[string]any{"field": "priority", "direction": "asc"}}); got.IsError {
			t.Errorf("query_items with %v = %+v", filter, got)
		}
	}

	for _, args := range []map[string]string{
		nil,
		{"project": "  "},
		{"project": "WEB", "about": "x"},
		{"project": "WEB", "cycle": strings.Repeat("x", 4001)},
	} {
		if _, code := get(args); code != -32602 {
			t.Errorf("prompts/get %v = %d", args, code)
		}
	}
}

func TestMCP_WriteProjectUpdatePrompt(t *testing.T) {
	env := newMCPEnv(t)
	// get returns the prompt's text, or the JSON-RPC error code (0 for none).
	get := func(args map[string]string) (string, int) {
		t.Helper()
		res := env.rpc(t, env.agent, "prompts/get", map[string]any{"name": "write_project_update", "arguments": args})
		if res.Error != nil {
			return "", res.Error.Code
		}
		var got struct {
			Messages []struct {
				Role    string `json:"role"`
				Content struct {
					Type, Text string
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(res.Result, &got); err != nil || len(got.Messages) != 1 || got.Messages[0].Role != "user" {
			t.Fatalf("prompts/get = %s", res.Result)
		}
		return got.Messages[0].Content.Text, 0
	}

	text, code := get(map[string]string{"project": "W```EB", "locale": "cs"})
	if code != 0 || !strings.Contains(text, "write a project update") || !strings.Contains(text, "````\nW```EB\n````") ||
		!strings.Contains(text, "write the update in the language of the locale ```\ncs\n```") {
		t.Fatalf("prompt = %d %s", code, text)
	}
	// Every tool the prompt names is a tool the server has.
	for _, tool := range []string{"list_projects", "get_project", "list_project_updates", "query_items", "post_project_update", "delete_project_update"} {
		if !strings.Contains(text, "`"+tool+"`") {
			t.Errorf("prompt doesn't name %s", tool)
		}
		if env.rpc(t, env.agent, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{}}).Error != nil {
			t.Errorf("%s is not a tool", tool)
		}
	}
	// The filters the prompt gives are ones the server accepts.
	project := map[string]any{"field": "project", "op": "in", "value": []any{"0190f3a4-0000-7000-8000-000000000001"}}
	for _, query := range []map[string]any{
		{"filter": map[string]any{"all": []any{
			project,
			map[string]any{"field": "status_category", "op": "in", "value": []any{"done"}},
			map[string]any{"field": "status_changed_at", "op": "after", "value": "2026-12-14T09:00:00Z"},
		}}},
		{"filter": map[string]any{"all": []any{
			project,
			map[string]any{"field": "status_category", "op": "in", "value": []any{"in_progress", "review"}},
		}}, "order_by": map[string]any{"field": "status_changed_at", "direction": "asc"}},
		{"filter": map[string]any{"all": []any{
			project,
			map[string]any{"field": "status_category", "op": "not_in", "value": []any{"done", "cancelled"}},
			map[string]any{"field": "due_on", "op": "on_or_before", "value": "@today+14"},
		}}, "order_by": map[string]any{"field": "due_on", "direction": "asc"}},
	} {
		if got := env.call(t, env.agent, "query_items", query); got.IsError {
			t.Errorf("query_items with %v = %+v", query, got)
		}
	}

	for _, args := range []map[string]string{
		nil,
		{"project": "  "},
		{"project": "WEB", "cycle": "Sprint 1"},
		{"project": strings.Repeat("x", 4001)},
	} {
		if _, code := get(args); code != -32602 {
			t.Errorf("prompts/get %v = %d", args, code)
		}
	}
}

func TestMCP_WorkNextItemPrompt(t *testing.T) {
	env := newMCPEnv(t)
	// get returns the prompt's text, or the JSON-RPC error code (0 for none).
	get := func(args map[string]string) (string, int) {
		t.Helper()
		res := env.rpc(t, env.agent, "prompts/get", map[string]any{"name": "work_next_item", "arguments": args})
		if res.Error != nil {
			return "", res.Error.Code
		}
		var got struct {
			Messages []struct {
				Role    string `json:"role"`
				Content struct {
					Type, Text string
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(res.Result, &got); err != nil || len(got.Messages) != 1 || got.Messages[0].Role != "user" {
			t.Fatalf("prompts/get = %s", res.Result)
		}
		return got.Messages[0].Content.Text, 0
	}

	text, code := get(map[string]string{"project": "OPS", "labels": "backend, ``` docs", "locale": "de"})
	if code != 0 || !strings.Contains(text, "```\nOPS\n```") || !strings.Contains(text, "````\nbackend, ``` docs\n````") || !strings.Contains(text, "```\nde\n```") {
		t.Fatalf("prompt = %d %s", code, text)
	}
	if plain, _ := get(map[string]string{"project": "OPS"}); strings.Contains(plain, "Take only items with one of the labels") {
		t.Errorf("prompt without labels narrows by labels: %s", plain)
	}
	// Every tool the prompt names is a tool the server has.
	for _, tool := range []string{"list_projects", "get_project", "next_item", "get_item", "list_comments", "set_status", "claim_item", "add_comment", "update_criterion", "release_claim"} {
		if !strings.Contains(text, "`"+tool+"`") {
			t.Errorf("prompt doesn't name %s", tool)
		}
		if env.rpc(t, env.agent, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{}}).Error != nil {
			t.Errorf("%s is not a tool", tool)
		}
	}

	for _, args := range []map[string]string{
		nil,
		{"project": "  "},
		{"project": "OPS", "cycle": "Sprint 1"},
		{"project": "OPS", "labels": strings.Repeat("x", 4001)},
	} {
		if _, code := get(args); code != -32602 {
			t.Errorf("prompts/get %v = %d", args, code)
		}
	}
}

func TestMCP_WriteReleaseNotesPrompt(t *testing.T) {
	env := newMCPEnv(t)
	// get returns the prompt's text, or the JSON-RPC error code (0 for none).
	get := func(args map[string]string) (string, int) {
		t.Helper()
		res := env.rpc(t, env.agent, "prompts/get", map[string]any{"name": "write_release_notes", "arguments": args})
		if res.Error != nil {
			return "", res.Error.Code
		}
		var got struct {
			Messages []struct {
				Role    string `json:"role"`
				Content struct {
					Type, Text string
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(res.Result, &got); err != nil || len(got.Messages) != 1 || got.Messages[0].Role != "user" {
			t.Fatalf("prompts/get = %s", res.Result)
		}
		return got.Messages[0].Content.Text, 0
	}

	text, code := get(map[string]string{"project": "WEB", "release": "1.4 ``` launch", "locale": "cs"})
	if code != 0 || !strings.Contains(text, "release notes") || !strings.Contains(text, "```\nWEB\n```") ||
		!strings.Contains(text, "Write notes for the release with this name") || !strings.Contains(text, "````\n1.4 ``` launch\n````") ||
		!strings.Contains(text, "write the notes in the language of the locale ```\ncs\n```") {
		t.Fatalf("prompt = %d %s", code, text)
	}
	if plain, _ := get(map[string]string{"project": "WEB"}); strings.Contains(plain, "Write notes for the release with this name") {
		t.Errorf("prompt without a release names one: %s", plain)
	}
	// Every tool the prompt names is a tool the server has.
	for _, tool := range []string{"list_projects", "get_project", "query_items", "get_item", "update_release"} {
		if !strings.Contains(text, "`"+tool+"`") {
			t.Errorf("prompt doesn't name %s", tool)
		}
		if env.rpc(t, env.agent, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{}}).Error != nil {
			t.Errorf("%s is not a tool", tool)
		}
	}
	// The filters the prompt gives are ones the server accepts.
	release := map[string]any{"field": "release", "op": "in", "value": []any{"0190f3a4-0000-7000-8000-000000000001"}}
	for _, category := range []map[string]any{
		{"field": "status_category", "op": "in", "value": []any{"done"}},
		{"field": "status_category", "op": "not_in", "value": []any{"done", "cancelled"}},
	} {
		query := map[string]any{"filter": map[string]any{"all": []any{release, category}}}
		if got := env.call(t, env.agent, "query_items", query); got.IsError {
			t.Errorf("query_items with %v = %+v", query, got)
		}
	}

	for _, args := range []map[string]string{
		nil,
		{"project": "  "},
		{"project": "WEB", "cycle": "Sprint 1"},
		{"project": "WEB", "release": strings.Repeat("x", 4001)},
	} {
		if _, code := get(args); code != -32602 {
			t.Errorf("prompts/get %v = %d", args, code)
		}
	}
}

func TestMCP_TriageNewItemsPrompt(t *testing.T) {
	env := newMCPEnv(t)
	// get returns the prompt's text, or the JSON-RPC error code (0 for none).
	get := func(args map[string]string) (string, int) {
		t.Helper()
		res := env.rpc(t, env.agent, "prompts/get", map[string]any{"name": "triage_new_items", "arguments": args})
		if res.Error != nil {
			return "", res.Error.Code
		}
		var got struct {
			Messages []struct {
				Role    string `json:"role"`
				Content struct {
					Type, Text string
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(res.Result, &got); err != nil || len(got.Messages) != 1 || got.Messages[0].Role != "user" {
			t.Fatalf("prompts/get = %s", res.Result)
		}
		return got.Messages[0].Content.Text, 0
	}

	text, code := get(map[string]string{"project": "W```EB", "days": "30", "locale": "de"})
	if code != 0 || !strings.Contains(text, "triage") || !strings.Contains(text, "````\nW```EB\n````") ||
		!strings.Contains(text, `"@now-30d"`) || strings.Contains(text, "{{days}}") || !strings.Contains(text, "```\nde\n```") {
		t.Fatalf("prompt = %d %s", code, text)
	}
	if plain, _ := get(map[string]string{"project": "WEB"}); !strings.Contains(plain, `"@now-14d"`) {
		t.Errorf("prompt without days doesn't look back 14 days: %s", plain)
	}
	// Every tool the prompt names is a tool the server has.
	for _, tool := range []string{"list_projects", "get_project", "query_items", "find_similar_items", "get_item", "add_label", "update_item_fields", "link_items"} {
		if !strings.Contains(text, "`"+tool+"`") {
			t.Errorf("prompt doesn't name %s", tool)
		}
		if env.rpc(t, env.agent, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{}}).Error != nil {
			t.Errorf("%s is not a tool", tool)
		}
	}
	// The filter the prompt gives is one the server accepts.
	query := map[string]any{"filter": map[string]any{"all": []any{
		map[string]any{"field": "project", "op": "in", "value": []any{"0190f3a4-0000-7000-8000-000000000001"}},
		map[string]any{"field": "status_category", "op": "in", "value": []any{"backlog"}},
		map[string]any{"field": "created_at", "op": "after", "value": "@now-30d"},
	}}, "order_by": map[string]any{"field": "created_at", "direction": "desc"}}
	if got := env.call(t, env.agent, "query_items", query); got.IsError {
		t.Errorf("query_items with %v = %+v", query, got)
	}

	for _, args := range []map[string]string{
		nil,
		{"project": "  "},
		{"project": "WEB", "days": "0"},
		{"project": "WEB", "days": "366"},
		{"project": "WEB", "days": "a week"},
		{"project": "WEB", "release": "1.0"},
	} {
		if _, code := get(args); code != -32602 {
			t.Errorf("prompts/get %v = %d", args, code)
		}
	}
}

func TestMCP_BreakDownItemPrompt(t *testing.T) {
	env := newMCPEnv(t)
	// get returns the prompt's text, or the JSON-RPC error code (0 for none).
	get := func(args map[string]string) (string, int) {
		t.Helper()
		res := env.rpc(t, env.agent, "prompts/get", map[string]any{"name": "break_down_item", "arguments": args})
		if res.Error != nil {
			return "", res.Error.Code
		}
		var got struct {
			Messages []struct {
				Role    string `json:"role"`
				Content struct {
					Type, Text string
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(res.Result, &got); err != nil || len(got.Messages) != 1 || got.Messages[0].Role != "user" {
			t.Fatalf("prompts/get = %s", res.Result)
		}
		return got.Messages[0].Content.Text, 0
	}

	text, code := get(map[string]string{"item": "WEB-1```", "locale": "cs"})
	if code != 0 || !strings.Contains(text, "sub-items") || !strings.Contains(text, "````\nWEB-1```\n````") ||
		!strings.Contains(text, "write the sub-items in the language of the locale ```\ncs\n```") {
		t.Fatalf("prompt = %d %s", code, text)
	}
	// Every tool the prompt names is a tool the server has.
	for _, tool := range []string{"get_item_by_ref", "list_comments", "get_project", "query_items", "create_item", "add_criterion"} {
		if !strings.Contains(text, "`"+tool+"`") {
			t.Errorf("prompt doesn't name %s", tool)
		}
		if env.rpc(t, env.agent, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{}}).Error != nil {
			t.Errorf("%s is not a tool", tool)
		}
	}
	// The filter the prompt gives is one the server accepts.
	query := map[string]any{"filter": map[string]any{"all": []any{
		map[string]any{"field": "parent", "op": "in", "value": []any{item1}},
	}}}
	if got := env.call(t, env.agent, "query_items", query); got.IsError {
		t.Errorf("query_items with %v = %+v", query, got)
	}

	for _, args := range []map[string]string{
		nil,
		{"item": "  "},
		{"locale": "de"},
		{"item": "WEB-1", "project": "WEB"},
	} {
		if _, code := get(args); code != -32602 {
			t.Errorf("prompts/get %v = %d", args, code)
		}
	}
}

func TestMCP_ReviewTimesheetPrompt(t *testing.T) {
	env := newMCPEnv(t)
	// get returns the prompt's text, or the JSON-RPC error code (0 for none).
	get := func(args map[string]string) (string, int) {
		t.Helper()
		res := env.rpc(t, env.agent, "prompts/get", map[string]any{"name": "review_timesheet", "arguments": args})
		if res.Error != nil {
			return "", res.Error.Code
		}
		var got struct {
			Messages []struct {
				Role    string `json:"role"`
				Content struct {
					Type, Text string
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(res.Result, &got); err != nil || len(got.Messages) != 1 || got.Messages[0].Role != "user" {
			t.Fatalf("prompts/get = %s", res.Result)
		}
		return got.Messages[0].Content.Text, 0
	}

	text, code := get(map[string]string{"days": "14", "locale": "de"})
	if code != 0 || !strings.Contains(text, "timesheet") || !strings.Contains(text, `"@now-14d"`) || !strings.Contains(text, "14 days ago") ||
		strings.Contains(text, "{{days}}") || !strings.Contains(text, "```\nde\n```") || !strings.Contains(text, "`spent_by` set to `principal`") {
		t.Fatalf("prompt = %d %s", code, text)
	}
	if plain, _ := get(nil); !strings.Contains(plain, `"@now-7d"`) {
		t.Errorf("prompt without days doesn't look back 7 days: %s", plain)
	}
	// Every tool the prompt names is a tool the server has.
	for _, tool := range []string{"whoami", "get_timesheet", "list_timesheet_entries", "get_timer", "query_items", "log_work"} {
		if !strings.Contains(text, "`"+tool+"`") {
			t.Errorf("prompt doesn't name %s", tool)
		}
		if env.rpc(t, env.agent, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{}}).Error != nil {
			t.Errorf("%s is not a tool", tool)
		}
	}
	// The filter the prompt gives is one the server accepts.
	query := map[string]any{"filter": map[string]any{"all": []any{
		map[string]any{"field": "assignee", "op": "in", "value": []any{testHumanID}},
		map[string]any{"field": "updated_at", "op": "after", "value": "@now-14d"},
	}}, "order_by": map[string]any{"field": "updated_at", "direction": "desc"}}
	if got := env.call(t, env.agent, "query_items", query); got.IsError {
		t.Errorf("query_items with %v = %+v", query, got)
	}

	for _, args := range []map[string]string{
		{"days": "0"},
		{"days": "32"},
		{"days": "a week"},
		{"project": "WEB"},
	} {
		if _, code := get(args); code != -32602 {
			t.Errorf("prompts/get %v = %d", args, code)
		}
	}
}

func TestMCP_ImportItemsPrompt(t *testing.T) {
	env := newMCPEnv(t)
	// get returns the prompt's text, or the JSON-RPC error code (0 for none).
	get := func(args map[string]string) (string, int) {
		t.Helper()
		res := env.rpc(t, env.agent, "prompts/get", map[string]any{"name": "import_items", "arguments": args})
		if res.Error != nil {
			return "", res.Error.Code
		}
		var got struct {
			Messages []struct {
				Role    string `json:"role"`
				Content struct {
					Type, Text string
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(res.Result, &got); err != nil || len(got.Messages) != 1 || got.Messages[0].Role != "user" {
			t.Fatalf("prompts/get = %s", res.Result)
		}
		return got.Messages[0].Content.Text, 0
	}

	text, code := get(map[string]string{"project": "W```EB", "locale": "cs"})
	if code != 0 || !strings.Contains(text, "import") || !strings.Contains(text, "````\nW```EB\n````") || !strings.Contains(text, "```\ncs\n```") ||
		!strings.Contains(text, "Never create labels") {
		t.Fatalf("prompt = %d %s", code, text)
	}
	// Every tool the prompt names is a tool the server has.
	for _, tool := range []string{"list_projects", "get_project", "list_members", "search_items", "create_item"} {
		if !strings.Contains(text, "`"+tool+"`") {
			t.Errorf("prompt doesn't name %s", tool)
		}
		if env.rpc(t, env.agent, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{}}).Error != nil {
			t.Errorf("%s is not a tool", tool)
		}
	}

	for _, args := range []map[string]string{
		nil,
		{"project": "  "},
		{"project": "WEB", "days": "7"},
	} {
		if _, code := get(args); code != -32602 {
			t.Errorf("prompts/get %v = %d", args, code)
		}
	}
}

func TestMCP_ListApps(t *testing.T) {
	env := newMCPEnv(t)
	got := env.call(t, env.agent, "list_apps", map[string]any{})
	apps, ok := got.Structured["apps"].([]any)
	if got.IsError || !ok || len(apps) != 0 {
		t.Fatalf("list_apps = %+v", got)
	}
}

func TestMCP_SetupWorkspacePrompt(t *testing.T) {
	env := newMCPEnv(t)
	var init struct {
		Capabilities struct {
			Prompts *struct{} `json:"prompts"`
		} `json:"capabilities"`
	}
	res := env.rpc(t, env.agent, "initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}})
	if err := json.Unmarshal(res.Result, &init); err != nil || init.Capabilities.Prompts == nil {
		t.Fatalf("initialize = %s", res.Result)
	}

	var list struct {
		Prompts []struct {
			Name      string `json:"name"`
			Arguments []struct {
				Name string `json:"name"`
			} `json:"arguments"`
		} `json:"prompts"`
	}
	if err := json.Unmarshal(env.rpc(t, env.agent, "prompts/list", nil).Result, &list); err != nil || len(list.Prompts) != 11 || list.Prompts[0].Name != "setup_workspace" || len(list.Prompts[0].Arguments) != 2 || list.Prompts[1].Name != "review_stuck_work" || len(list.Prompts[1].Arguments) != 3 || list.Prompts[2].Name != "plan_cycle" || len(list.Prompts[2].Arguments) != 3 || list.Prompts[3].Name != "review_cycle" || len(list.Prompts[3].Arguments) != 3 || list.Prompts[4].Name != "write_project_update" || len(list.Prompts[4].Arguments) != 2 || list.Prompts[5].Name != "work_next_item" || len(list.Prompts[5].Arguments) != 3 || list.Prompts[6].Name != "write_release_notes" || len(list.Prompts[6].Arguments) != 3 || list.Prompts[7].Name != "triage_new_items" || len(list.Prompts[7].Arguments) != 3 || list.Prompts[8].Name != "break_down_item" || len(list.Prompts[8].Arguments) != 2 || list.Prompts[9].Name != "review_timesheet" || len(list.Prompts[9].Arguments) != 2 || list.Prompts[10].Name != "import_items" || len(list.Prompts[10].Arguments) != 2 {
		t.Fatalf("prompts/list = %+v", list)
	}

	var got struct {
		Messages []struct {
			Role    string `json:"role"`
			Content struct {
				Type, Text string
			} `json:"content"`
		} `json:"messages"`
	}
	res = env.rpc(t, env.agent, "prompts/get", map[string]any{"name": "setup_workspace", "arguments": map[string]string{"locale": "cs", "about": "A bakery with ``` three shops"}})
	if err := json.Unmarshal(res.Result, &got); err != nil || len(got.Messages) != 1 || got.Messages[0].Role != "user" {
		t.Fatalf("prompts/get = %s", res.Result)
	}
	text := got.Messages[0].Content.Text
	// Every tool the prompt names is a tool the server has.
	for _, tool := range []string{"get_config", "get_config_schema", "list_members", "list_apps", "list_playbooks", "render_playbook", "create_change_set", "update_change_set", "preview_change_set"} {
		if !strings.Contains(text, "`"+tool+"`") {
			t.Errorf("prompt doesn't name %s", tool)
		}
		if env.rpc(t, env.agent, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{}}).Error != nil {
			t.Errorf("%s is not a tool", tool)
		}
	}
	if !strings.Contains(text, "````\nA bakery with ``` three shops\n````") || !strings.Contains(text, "```\ncs\n```") {
		t.Errorf("prompt arguments = %s", text)
	}

	for _, params := range []map[string]any{
		{"name": "nothing"},
		{"name": "setup_workspace", "arguments": map[string]string{"other": "x"}},
		{"name": "setup_workspace", "arguments": map[string]string{"about": strings.Repeat("x", 4001)}},
	} {
		if res := env.rpc(t, env.agent, "prompts/get", params); res.Error == nil || res.Error.Code != -32602 {
			t.Errorf("prompts/get %v = %s", params, res.Result)
		}
	}
}
