package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	server "github.com/meadowboard/server"
	"github.com/meadowboard/server/internal/mcp"
)

const searchManifestURL = "https://search.example.com/manifest.json"

// appToolRequest calls an app tool handler as the given principal.
func (e *appsEnv) appToolRequest(t *testing.T, p Principal, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept-Language", "de")
	ctx := context.WithValue(req.Context(), workspaceKey{}, Workspace{ID: testWorkspaceID, DB: e.db})
	req = req.WithContext(context.WithValue(ctx, principalKey{}, p))
	rec := httptest.NewRecorder()
	if method == http.MethodGet {
		e.api.listAppTools(rec, req)
	} else {
		req.SetPathValue("toolName", strings.TrimPrefix(path, "/v1/app-tools/"))
		e.api.callAppTool(rec, req)
	}
	return rec
}

func (e *appsEnv) principal(t *testing.T, id string, scopes ...string) Principal {
	t.Helper()
	actor, err := e.db.GetActor(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return Principal{Actor: actor, OnBehalfOfID: testHumanID, Role: "member", Scopes: scopes}
}

func toolNames(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	var out struct {
		Tools []appToolJSON `json:"tools"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	names := []string{}
	for _, tool := range out.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func TestAppTools_ListAndCall(t *testing.T) {
	env := newAppsEnv(t)
	env.manifests[searchManifestURL] = manifestJSON("com.example.search", "https://search.example.com",
		`"mcp_tool_prefix":"search","mcp_tools":[{"name":"find","description_key":"tools.find","endpoint":"/mcp/find",
			"input_schema":{"type":"object","required":["query"],"additionalProperties":false,
				"properties":{"query":{"type":"string","minLength":1},"limit":{"type":"integer","maximum":50}}}}]`)
	files := env.install(t, filesManifestURL, "items:read", "comments:write")
	search := env.install(t, searchManifestURL, "items:read")
	calls := &fakeAppCalls{status: http.StatusOK, body: `{"content":[
		{"type":"text","text":"2 results"},
		{"type":"resource_link","uri":"https://search.example.com/r/1","name":"Spec"},
		{"type":"image","data":"…","mimeType":"image/png"},
		{"type":"text"}],
		"structuredContent":{"count":2},"isError":false,"_meta":{"x":1}}`}
	env.api.opts.AppCalls = calls

	session := env.principal(t, testHumanID)
	session.AllScopes, session.SessionID = true, "s1"
	agent := env.principal(t, testAgentID, "items:read")

	// Who sees which tools: every scope the app was granted, or none.
	for _, tc := range []struct {
		name string
		p    Principal
		want []string
	}{
		{"a session sees every app's tools", session, []string{"files__search", "search__find"}},
		{"an agent sees apps within its scopes", agent, []string{"search__find"}},
		{"with more scopes, more apps", env.principal(t, testAgentID, "items:read", "comments:write"), []string{"files__search", "search__find"}},
		{"without the scopes, none", env.principal(t, testAgentID, "comments:read"), []string{}},
		{"apps see none", env.principal(t, files.AppID, "items:read", "comments:write"), []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := toolNames(t, env.appToolRequest(t, tc.p, http.MethodGet, "/v1/app-tools", ""))
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("tools = %v, want %v", got, tc.want)
			}
		})
	}

	// A call is forwarded, signed, with the caller and its principal, and the result is passed on.
	rec := env.appToolRequest(t, agent, http.MethodPost, "/v1/app-tools/search__find", `{"arguments":{"query":"login","limit":5}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("call = %d %s", rec.Code, rec.Body)
	}
	if got := rec.Body.String(); got != `{"content":[{"type":"text","text":"2 results"},{"type":"resource_link","uri":"https://search.example.com/r/1","name":"Spec"}],"structuredContent":{"count":2},"isError":false}`+"\n" {
		t.Fatalf("result = %s", got)
	}
	sent := calls.calls[0]
	var body map[string]any
	_ = json.Unmarshal(sent.Body, &body)
	if sent.URL != "https://search.example.com/mcp/find" || sent.ID != body["call_id"] || body["tool"] != "find" ||
		body["actor_id"] != testAgentID || body["on_behalf_of_actor_id"] != testHumanID || sent.Timeout != 30*time.Second ||
		sent.ReadLimit != 1<<20 || len(sent.Secrets) != 1 || sent.Secrets[0] != search.WebhookSecret.Secret {
		t.Fatalf("call = %+v %s", sent, sent.Body)
	}
	if args, _ := json.Marshal(body["arguments"]); string(args) != `{"limit":5,"query":"login"}` {
		t.Fatalf("arguments = %s", args)
	}

	// Rejections never reach the app.
	for _, tc := range []struct {
		name, tool, body string
		p                Principal
		status           int
		reason, detail   string
	}{
		{"unknown tool", "search__nope", `{"arguments":{}}`, agent, http.StatusNotFound, "app_tool.not_found", ""},
		{"outside the caller's scopes", "files__search", `{"arguments":{}}`, agent, http.StatusNotFound, "app_tool.not_found", ""},
		{"an app calling", "search__find", `{"arguments":{"query":"x"}}`, env.principal(t, files.AppID, "items:read"), http.StatusNotFound, "app_tool.not_found", ""},
		{"missing argument", "search__find", `{"arguments":{}}`, agent, http.StatusUnprocessableEntity, "app_tool.args_invalid", "/query"},
		{"wrong type", "search__find", `{"arguments":{"query":"x","limit":"many"}}`, agent, http.StatusUnprocessableEntity, "app_tool.args_invalid", "/limit"},
		{"unknown argument", "search__find", `{"arguments":{"query":"x","sql":"drop"}}`, agent, http.StatusUnprocessableEntity, "app_tool.args_invalid", "/sql"},
		{"arguments not an object", "search__find", `{"arguments":["x"]}`, agent, http.StatusBadRequest, "problem.bad_request", ""},
		{"no arguments", "search__find", `{}`, agent, http.StatusBadRequest, "problem.bad_request", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(calls.calls)
			rec := env.appToolRequest(t, tc.p, http.MethodPost, "/v1/app-tools/"+tc.tool, tc.body)
			assertProblem(t, rec, tc.status, tc.reason)
			if tc.detail != "" && !strings.Contains(rec.Body.String(), tc.detail) {
				t.Fatalf("problem = %s, want detail %s", rec.Body, tc.detail)
			}
			if len(calls.calls) != before {
				t.Fatal("the app was called")
			}
		})
	}

	// Whatever goes wrong on the app's side is app_tool.failed.
	for _, tc := range []struct {
		name   string
		status int
		body   string
		err    error
	}{
		{"unreachable", 0, "", errors.New("timeout")},
		{"not 200", http.StatusBadRequest, `{"content":[]}`, nil},
		{"not a tool result", http.StatusOK, `{"result":"x"}`, nil},
		{"too large", http.StatusOK, `{"content":[{"type":"text","text":"` + strings.Repeat("x", 1<<20) + `"}]}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls.status, calls.body, calls.err = tc.status, tc.body, tc.err
			assertProblem(t, env.appToolRequest(t, agent, http.MethodPost, "/v1/app-tools/search__find", `{"arguments":{"query":"x"}}`),
				http.StatusBadGateway, "app_tool.failed")
		})
	}

	// An app's own error result is passed on as one.
	calls.status, calls.body, calls.err = http.StatusOK, `{"content":[{"type":"text","text":"Index offline"}],"isError":true,"structuredContent":"x"}`, nil
	rec = env.appToolRequest(t, agent, http.MethodPost, "/v1/app-tools/search__find", `{"arguments":{"query":"x"}}`)
	if rec.Body.String() != `{"content":[{"type":"text","text":"Index offline"}],"isError":true}`+"\n" {
		t.Fatalf("error result = %d %s", rec.Code, rec.Body)
	}

	// An uninstalled app's tools are gone.
	if rec := env.session(t, "admin", http.MethodDelete, "/v1/apps/"+search.AppID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("uninstall = %d %s", rec.Code, rec.Body)
	}
	if got := toolNames(t, env.appToolRequest(t, agent, http.MethodGet, "/v1/app-tools", "")); len(got) != 0 {
		t.Fatalf("tools after uninstall = %v", got)
	}
}

func TestAppTools_SchemasNeverLoadOtherDocuments(t *testing.T) {
	if _, err := compileAppSchema(json.RawMessage(`{"type":"object","properties":{"a":{"$ref":"https://evil.example.com/s.json"}}}`)); err == nil {
		t.Fatal("compiled a schema that refers to another document")
	}
	s, err := compileAppSchema(json.RawMessage(`{"type":"object","$defs":{"q":{"type":"string"}},"properties":{"q":{"$ref":"#/$defs/q"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if field, ok := validateAppArgs(s, json.RawMessage(`{"q":1}`)); ok || field != "/q" {
		t.Fatalf("validate = %q, %v", field, ok)
	}
}

// listedTool is a tool in an MCP tools/list result.
type listedTool struct {
	Name        string         `json:"name"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations"`
}

func TestMCP_AppTools(t *testing.T) {
	env := newAppsEnv(t)
	env.manifests[searchManifestURL] = manifestJSON("com.example.search", "https://search.example.com",
		`"mcp_tool_prefix":"search","mcp_tools":[{"name":"find","description_key":"tools.find","endpoint":"/mcp/find",
			"input_schema":{"type":"object","required":["query"],"properties":{"query":{"type":"string"}}}}]`)
	env.install(t, searchManifestURL, "items:read")
	calls := &fakeAppCalls{status: http.StatusOK, body: `{"content":[{"type":"text","text":"Found 2"}],"structuredContent":{"count":2}}`}
	env.api.opts.AppCalls = calls
	s, err := mcp.New(env.api, server.OpenAPI, "test")
	if err != nil {
		t.Fatal(err)
	}
	m := &mcpEnv{proposalsEnv: env.proposalsEnv, mcp: s}

	var list struct {
		Tools []listedTool `json:"tools"`
	}
	if err := json.Unmarshal(m.rpc(t, env.agent, "tools/list", nil).Result, &list); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list.Tools, func(tool listedTool) bool { return tool.Name == "search__find" })
	if i < 0 || list.Tools[i].InputSchema["type"] != "object" || list.Tools[i].Annotations["openWorldHint"] != true {
		t.Fatalf("tools/list = %+v", list.Tools)
	}

	got := m.call(t, env.agent, "search__find", map[string]any{"query": "login"})
	if got.IsError || len(got.Content) != 1 || got.Content[0].Text != "Found 2" || got.Structured["count"] != float64(2) || len(calls.calls) != 1 {
		t.Fatalf("call = %+v", got)
	}
	// Invalid arguments are a tool error the model can read, and never reach the app.
	got = m.call(t, env.agent, "search__find", map[string]any{})
	if !got.IsError || !strings.Contains(got.Content[0].Text, "app_tool.args_invalid") || got.Structured != nil || len(calls.calls) != 1 {
		t.Fatalf("invalid call = %+v", got)
	}
	// An unknown app tool is a protocol error, like any unknown tool.
	if res := m.rpc(t, env.agent, "tools/call", map[string]any{"name": "search__nope", "arguments": map[string]any{}}); res.Error == nil {
		t.Fatalf("unknown app tool = %s", res.Result)
	}
}
