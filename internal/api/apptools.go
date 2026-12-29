package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"

	"github.com/meadowboard/server/internal/appmanifest"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/webhooks"
)

// App tool calls (specs/app-manifest.md, MCP tool calls).
const (
	appToolTimeout   = 30 * time.Second
	maxAppToolAnswer = 1 << 20
)

type appToolJSON struct {
	Name        string          `json:"name"`
	AppID       string          `json:"app_id"`
	Tool        string          `json:"tool"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// manifestTool is an MCP tool in the stored manifest.
type manifestTool struct {
	Name           string          `json:"name"`
	DescriptionKey string          `json:"description_key"`
	InputSchema    json.RawMessage `json:"input_schema"`
	Endpoint       string          `json:"endpoint"`
	ActForCaller   bool            `json:"act_for_caller"`
}

// appTool is one tool of an installed app the caller may call.
type appTool struct {
	app      store.AppRecord
	tool     manifestTool
	exposed  appToolJSON
	endpoint string
}

// appTools lists the tools of the installed, active apps the caller may
// call: apps can't, and others need every scope the app was granted.
func (a *API) appTools(r *http.Request, ws Workspace, p Principal) ([]appTool, error) {
	if p.Actor.Kind == "app" {
		return nil, nil
	}
	apps, err := ws.DB.ListInstalledApps(r.Context())
	if err != nil {
		return nil, err
	}
	var out []appTool
	for _, app := range apps {
		allowed := true
		for _, s := range app.GrantedScopes {
			allowed = allowed && p.Has(s)
		}
		if !allowed {
			continue
		}
		var m struct {
			Locales  []string       `json:"locales"`
			BaseURL  string         `json:"base_url"`
			Prefix   string         `json:"mcp_tool_prefix"`
			MCPTools []manifestTool `json:"mcp_tools"`
		}
		if json.Unmarshal(app.Manifest, &m) != nil || m.Prefix == "" || len(m.MCPTools) == 0 {
			continue
		}
		actor, err := ws.DB.GetActor(r.Context(), app.ActorID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && actor.Status != "active") {
			continue
		} else if err != nil {
			return nil, err
		}
		catalogues := appmanifest.Catalogues(app.Catalogues)
		for _, t := range m.MCPTools {
			desc, ok := catalogues.Message(m.Locales, r.Header.Get("Accept-Language"), t.DescriptionKey)
			if !ok || strings.TrimSpace(desc) == "" {
				desc = t.Name
			}
			out = append(out, appTool{app: app, tool: t, endpoint: appURL(m.BaseURL, t.Endpoint),
				exposed: appToolJSON{Name: m.Prefix + "__" + t.Name, AppID: app.ActorID, Tool: t.Name, Description: desc, InputSchema: t.InputSchema}})
		}
	}
	return out, nil
}

// listAppTools is GET /v1/app-tools.
func (a *API) listAppTools(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	ws, _ := WorkspaceFrom(r.Context())
	tools, err := a.appTools(r, ws, p)
	if err != nil {
		a.internalError(w, r, "list app tools", err)
		return
	}
	out := struct {
		Tools []appToolJSON `json:"tools"`
	}{Tools: []appToolJSON{}}
	for _, t := range tools {
		out.Tools = append(out.Tools, t.exposed)
	}
	writeJSON(w, http.StatusOK, out)
}

// callAppTool is POST /v1/app-tools/{toolName}: it checks the arguments,
// forwards the call to the app, signed, and answers with the app's result.
func (a *API) callAppTool(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	ws, _ := WorkspaceFrom(r.Context())
	var in struct {
		Arguments json.RawMessage `json:"arguments"`
	}
	if !a.decodeJSONBody(w, r, &in, false) {
		return
	}
	if len(in.Arguments) == 0 || in.Arguments[0] != '{' {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/arguments")
		return
	}
	tools, err := a.appTools(r, ws, p)
	if err != nil {
		a.internalError(w, r, "list app tools", err)
		return
	}
	var tool *appTool
	for i := range tools {
		if tools[i].exposed.Name == r.PathValue("toolName") {
			tool = &tools[i]
		}
	}
	if tool == nil {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "app_tool.not_found")
		return
	}
	schema, err := compileAppSchema(tool.tool.InputSchema)
	if err != nil {
		writeProblem(w, r, a.opts.Messages, http.StatusBadGateway, "app_tool.failed")
		return
	}
	if field, ok := validateAppArgs(schema, in.Arguments); !ok {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "app_tool.args_invalid", field)
		return
	}

	now := a.opts.Clock.Now()
	secretList, err := webhooks.AppSecrets(a.opts.SecretKey, ws.ID, tool.app, now)
	if errors.Is(err, webhooks.ErrNoSecret) {
		writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "app.secret_key_missing")
		return
	} else if err != nil {
		a.internalError(w, r, "open app signing secret", err)
		return
	}
	callID := a.opts.IDs.NewID().String()
	accessToken := ""
	if tool.tool.ActForCaller {
		if accessToken, err = a.issueCallToken(ws, tool.app, p, now); err != nil {
			a.internalError(w, r, "issue app call token", err)
			return
		}
	}
	body, err := json.Marshal(struct { //nolint:gosec // The app needs the call token; it goes to nobody else.
		CallID       string          `json:"call_id"`
		Tool         string          `json:"tool"`
		Arguments    json.RawMessage `json:"arguments"`
		ActorID      string          `json:"actor_id"`
		OnBehalfOfID string          `json:"on_behalf_of_actor_id"`
		AccessToken  string          `json:"access_token,omitempty"`
	}{callID, tool.tool.Name, in.Arguments, p.Actor.ID, p.OnBehalfOfID, accessToken})
	if err != nil {
		a.internalError(w, r, "encode app tool call", err)
		return
	}
	caller := a.opts.AppCalls
	if caller == nil {
		caller = &webhooks.Sender{}
	}
	resp, err := caller.Send(r.Context(), webhooks.Request{URL: tool.endpoint, ID: callID, Body: body, Secrets: secretList, At: now,
		ReadLimit: maxAppToolAnswer, Timeout: appToolTimeout})
	if err != nil || resp.Status != http.StatusOK || resp.TooLarge {
		writeProblem(w, r, a.opts.Messages, http.StatusBadGateway, "app_tool.failed")
		return
	}
	result, ok := cleanToolResult(resp.Body)
	if !ok {
		writeProblem(w, r, a.opts.Messages, http.StatusBadGateway, "app_tool.failed")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// appToolResult is an MCP tool result as the API passes it on.
type appToolResult struct {
	Content           []json.RawMessage `json:"content"`
	StructuredContent json.RawMessage   `json:"structuredContent,omitempty"`
	IsError           bool              `json:"isError"`
}

// cleanToolResult keeps an app's text and resource_link content blocks as
// they are, its structuredContent when it is an object, and isError. ok is
// false when the answer isn't a tool result.
func cleanToolResult(raw []byte) (appToolResult, bool) {
	var in struct {
		Content           []json.RawMessage `json:"content"`
		StructuredContent json.RawMessage   `json:"structuredContent"`
		IsError           *bool             `json:"isError"`
	}
	if json.Unmarshal(raw, &in) != nil || in.Content == nil {
		return appToolResult{}, false
	}
	out := appToolResult{Content: []json.RawMessage{}, IsError: in.IsError != nil && *in.IsError}
	for _, block := range in.Content {
		var b struct {
			Type string  `json:"type"`
			Text *string `json:"text"`
			URI  *string `json:"uri"`
			Name *string `json:"name"`
		}
		if json.Unmarshal(block, &b) != nil {
			continue
		}
		if (b.Type == "text" && b.Text != nil) || (b.Type == "resource_link" && b.URI != nil && b.Name != nil) {
			out.Content = append(out.Content, block)
		}
	}
	if s := bytes.TrimSpace(in.StructuredContent); len(s) > 0 && s[0] == '{' {
		out.StructuredContent = s
	}
	return out, true
}

// compileAppSchema compiles an app's input schema. It never loads another
// document: references outside the schema fail to compile.
func compileAppSchema(raw json.RawMessage) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.UseLoader(noLoader{})
	c.DefaultDraft(jsonschema.Draft2020)
	const url = "urn:meadowboard:app-tool-input"
	if err := c.AddResource(url, doc); err != nil {
		return nil, err
	}
	return c.Compile(url)
}

// noLoader refuses every external schema.
type noLoader struct{}

func (noLoader) Load(string) (any, error) { return nil, errors.New("external schemas are not loaded") }

// validateAppArgs checks arguments against an app's input schema. On
// failure it returns a JSON pointer to the first invalid argument.
func validateAppArgs(s *jsonschema.Schema, args json.RawMessage) (string, bool) {
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(args))
	if err != nil {
		return "", false
	}
	err = s.Validate(inst)
	if err == nil {
		return "", true
	}
	var verr *jsonschema.ValidationError
	if !errors.As(err, &verr) {
		return "", false
	}
	for len(verr.Causes) > 0 {
		verr = verr.Causes[0]
	}
	loc := verr.InstanceLocation
	switch k := verr.ErrorKind.(type) {
	case *kind.AdditionalProperties:
		loc = append(slices.Clone(loc), slices.Min(k.Properties))
	case *kind.Required:
		loc = append(slices.Clone(loc), slices.Min(k.Missing))
	}
	if len(loc) == 0 {
		return "", false
	}
	return "/" + strings.Join(loc, "/"), false
}
