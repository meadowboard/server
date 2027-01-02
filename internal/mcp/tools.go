package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/meadowboard/server/internal/apiclient"
)

// readAnnotations are a read tool's hints (specs/mcp.md, Read tools). A
// read tool whose operation needs a write scope changes something, so it is
// not read-only; it neither deletes nor gives the same result twice.
func readAnnotations(t *readTool) map[string]any {
	if t.Writes {
		return map[string]any{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": false, "openWorldHint": t.OpenWorld}
	}
	return map[string]any{"readOnlyHint": true, "openWorldHint": t.OpenWorld}
}

// list returns the tools the caller could use (specs/mcp.md, Which tools a
// caller sees).
func (s *Server) list(who caller) []map[string]any {
	tools := []map[string]any{}
	for _, name := range s.tools.order {
		if t, ok := s.tools.reads[name]; ok {
			if !t.visibleTo(who) {
				continue
			}
			tool := map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"inputSchema": t.InputSchema,
				"annotations": readAnnotations(t),
			}
			if t.OutputSchema != nil {
				tool["outputSchema"] = t.OutputSchema
			}
			tools = append(tools, tool)
			continue
		}
		t := s.tools.mutations[name]
		if !t.visibleTo(who) {
			continue
		}
		tools = append(tools, map[string]any{
			"name":         t.Name,
			"description":  t.Description,
			"inputSchema":  t.InputSchema,
			"outputSchema": s.tools.mutationResult,
			"annotations": map[string]any{
				"readOnlyHint": false, "destructiveHint": destructive[t.Mutation],
				"idempotentHint": t.Commutative, "openWorldHint": false,
			},
		})
	}
	return tools
}

// visibleTo reports whether the caller's token has one of the operation's
// scopes, or the operation names none (specs/mcp.md, Which tools a caller
// sees). The API still returns only what the caller may see.
func (t *readTool) visibleTo(who caller) bool {
	return len(t.Scopes) == 0 || slices.ContainsFunc(t.Scopes, func(s string) bool { return slices.Contains(who.Scopes, s) })
}

// visibleTo reports whether the caller may use the mutation: its actor
// kind may submit it, and the token has its scopes, or items:propose for a
// proposable mutation.
func (t *mutationTool) visibleTo(who caller) bool {
	if !slices.Contains(t.Actors, who.Actor.Kind) {
		return false
	}
	if t.Proposable && slices.Contains(who.Scopes, "items:propose") {
		return true
	}
	for _, s := range t.Scopes {
		if !slices.Contains(who.Scopes, s) {
			return false
		}
	}
	return true
}

// toolResult is the result of tools/call.
func toolResult(text string, structured any, isError bool) map[string]any {
	res := map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isError}
	if structured != nil {
		res["structuredContent"] = structured
	}
	return res
}

// callRead makes the read tool's API request and returns its response.
func (s *Server) callRead(ctx context.Context, c *apiclient.ClientWithResponses, t *readTool, args map[string]json.RawMessage) (map[string]any, error) {
	path := t.Path
	query := url.Values{}
	body := map[string]json.RawMessage{}
	for name, raw := range args {
		switch {
		case slices.Contains(t.Body, name):
			body[name] = raw
		case !slices.ContainsFunc(t.Params, func(p param) bool { return p.Name == name }):
			return readError(argsInvalid("/" + name)), nil
		}
	}
	for _, p := range t.Params {
		raw, ok := args[p.Name]
		if !ok || string(raw) == "null" {
			if p.Required {
				return readError(argsInvalid("/" + p.Name)), nil
			}
			continue
		}
		values, ok := paramValues(raw, p)
		if !ok {
			return readError(argsInvalid("/" + p.Name)), nil
		}
		if p.In == "path" {
			if len(values) != 1 {
				return readError(argsInvalid("/" + p.Name)), nil
			}
			path = strings.ReplaceAll(path, "{"+p.Name+"}", url.PathEscape(values[0]))
			continue
		}
		if p.Explode {
			query[p.Name] = values
		} else {
			query.Set(p.Name, strings.Join(values, ","))
		}
	}
	u, err := url.Parse(strings.TrimSuffix(c.ClientInterface.(*apiclient.Client).Server, "/") + path)
	if err != nil {
		return nil, err
	}
	u.RawQuery = query.Encode()
	var reqBody io.Reader
	if len(t.Body) > 0 {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reqBody = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, t.Method, u.String(), reqBody)
	if err != nil {
		return nil, err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := do(ctx, c, req)
	if err != nil {
		return nil, err
	}
	switch {
	case resp.status == http.StatusUnauthorized:
		return nil, errUnauthorized
	case resp.status/100 != 2:
		return readError(problemResult(resp)), nil
	}
	var structured map[string]any
	if err := json.Unmarshal(resp.body, &structured); err != nil {
		return nil, fmt.Errorf("%s: decode response: %w", t.Name, err)
	}
	return toolResult(string(resp.body), structured, false), nil
}

// paramValues turns a tool argument into the parameter's string values.
func paramValues(raw json.RawMessage, p param) ([]string, bool) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, false
	}
	scalar := func(x any) (string, bool) {
		switch x := x.(type) {
		case string:
			return x, true
		case float64:
			return strconv.FormatFloat(x, 'f', -1, 64), true
		case bool:
			return strconv.FormatBool(x), true
		}
		return "", false
	}
	if list, ok := v.([]any); ok {
		out := make([]string, 0, len(list))
		for _, x := range list {
			s, ok := scalar(x)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	}
	s, ok := scalar(v)
	return []string{s}, ok
}

// response is an API response read in full.
type response struct {
	status int
	body   []byte
}

func do(ctx context.Context, c *apiclient.ClientWithResponses, req *http.Request) (response, error) {
	client := c.ClientInterface.(*apiclient.Client)
	for _, edit := range client.RequestEditors {
		if err := edit(ctx, req); err != nil {
			return response{}, err
		}
	}
	resp, err := client.Client.Do(req)
	if err != nil {
		return response{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	return response{status: resp.StatusCode, body: body}, err
}

// problemResult turns an API problem document into a tool error, so the
// model can read why and correct itself.
func problemResult(resp response) map[string]any {
	var p struct {
		ReasonKey string `json:"reason_key"`
		Detail    string `json:"detail"`
	}
	_ = json.Unmarshal(resp.body, &p)
	if p.ReasonKey == "" {
		p.ReasonKey = "problem.http_" + strconv.Itoa(resp.status)
	}
	return toolResult(rejectedText(p.ReasonKey, p.Detail), map[string]any{"status": "rejected", "reason_key": p.ReasonKey}, true)
}

// readError drops the structured content of a read tool's error, which
// would not match the tool's output schema; the text says what failed.
func readError(res map[string]any) map[string]any {
	delete(res, "structuredContent")
	return res
}

func argsInvalid(pointer string) map[string]any {
	return toolResult(rejectedText("mutation.args_invalid", pointer), map[string]any{"status": "rejected", "reason_key": "mutation.args_invalid"}, true)
}

func rejectedText(reasonKey, detail string) string {
	text := "Rejected: " + reasonKey + "."
	if detail != "" {
		text += " " + detail
	}
	return text
}

// callMutation submits the tool's mutation with POST /v1/mutations.
func (s *Server) callMutation(ctx context.Context, c *apiclient.ClientWithResponses, t *mutationTool, args map[string]json.RawMessage) (map[string]any, error) {
	m := map[string]any{"name": t.Mutation, "version": t.Version}
	mutationArgs := map[string]json.RawMessage{}
	for k, v := range args {
		switch k {
		case "client_mutation_id":
			var id string
			if json.Unmarshal(v, &id) != nil {
				return argsInvalid("/client_mutation_id"), nil
			}
			m["client_mutation_id"] = id
		case "base_item_version":
			var version int64
			if json.Unmarshal(v, &version) != nil {
				return argsInvalid("/base_item_version"), nil
			}
			m["base"] = map[string]any{"item_version": version}
		case "evidence":
			m["evidence"] = v
		default:
			mutationArgs[k] = v
		}
	}
	if _, ok := m["client_mutation_id"]; !ok {
		m["client_mutation_id"] = newMutationID()
	}
	// created names the new entity in the result, so the model can refer
	// to it in later calls.
	var created string
	if t.Creates != "" {
		var id string
		if v, ok := mutationArgs[t.Creates]; !ok || string(v) == "null" {
			id = newMutationID()
			mutationArgs[t.Creates], _ = json.Marshal(id)
		} else if json.Unmarshal(v, &id) != nil {
			return argsInvalid("/" + t.Creates), nil
		}
		created = " New " + t.Creates + " " + id + "."
	}
	m["args"] = mutationArgs
	body, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	resp, err := c.SubmitMutationWithBodyWithResponse(ctx, "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	r := response{status: resp.StatusCode(), body: resp.Body}
	switch {
	case r.status == http.StatusUnauthorized:
		return nil, errUnauthorized
	case r.status != http.StatusOK:
		return problemResult(r), nil
	}
	var result struct {
		Status     string `json:"status"`
		Seq        int64  `json:"seq"`
		ProposalID string `json:"proposal_id"`
	}
	var structured map[string]any
	if err := json.Unmarshal(r.body, &result); err != nil || json.Unmarshal(r.body, &structured) != nil {
		return nil, fmt.Errorf("%s: decode result: %w", t.Name, err)
	}
	switch result.Status {
	case "applied":
		return toolResult(fmt.Sprintf("Applied. seq %d.", result.Seq)+created, structured, false), nil
	case "proposed":
		return toolResult("Proposed for review as proposal "+result.ProposalID+"."+created, structured, false), nil
	case "conflict":
		return toolResult("Conflict: the item changed since the version you read. Read it again and retry with its current version as base_item_version.", structured, true), nil
	}
	return toolResult("Result: "+result.Status+".", structured, true), nil
}

// appTools lists the app tools the caller may call (GET /v1/app-tools) as
// MCP tools. Their results come from the app, outside Meadowboard.
func (s *Server) appTools(ctx context.Context, c *apiclient.ClientWithResponses) ([]map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(c.ClientInterface.(*apiclient.Client).Server, "/")+"/app-tools", nil)
	if err != nil {
		return nil, err
	}
	resp, err := do(ctx, c, req)
	if err != nil {
		return nil, err
	}
	switch {
	case resp.status == http.StatusUnauthorized:
		return nil, errUnauthorized
	case resp.status != http.StatusOK:
		return nil, fmt.Errorf("list app tools: %d", resp.status)
	}
	var out struct {
		Tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"input_schema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(resp.body, &out); err != nil {
		return nil, fmt.Errorf("list app tools: %w", err)
	}
	tools := make([]map[string]any, 0, len(out.Tools))
	for _, t := range out.Tools {
		tools = append(tools, map[string]any{
			"name":        t.Name,
			"description": t.Description,
			"inputSchema": t.InputSchema,
			"annotations": map[string]any{"openWorldHint": true},
		})
	}
	return tools, nil
}

// callAppTool calls an app tool with POST /v1/app-tools/{name}. found is
// false when the caller has no such tool.
func (s *Server) callAppTool(ctx context.Context, c *apiclient.ClientWithResponses, name string, args map[string]json.RawMessage) (res map[string]any, found bool, err error) {
	if args == nil {
		args = map[string]json.RawMessage{}
	}
	raw, err := json.Marshal(map[string]any{"arguments": args})
	if err != nil {
		return nil, false, err
	}
	u := strings.TrimSuffix(c.ClientInterface.(*apiclient.Client).Server, "/") + "/app-tools/" + url.PathEscape(name)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(raw))
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := do(ctx, c, req)
	if err != nil {
		return nil, false, err
	}
	switch {
	case resp.status == http.StatusUnauthorized:
		return nil, false, errUnauthorized
	case resp.status == http.StatusNotFound:
		return nil, false, nil
	case resp.status != http.StatusOK:
		// Errors the server makes itself carry the reason and no structured content.
		return readError(problemResult(resp)), true, nil
	}
	if err := json.Unmarshal(resp.body, &res); err != nil {
		return nil, true, fmt.Errorf("%s: decode app tool result: %w", name, err)
	}
	return res, true, nil
}
