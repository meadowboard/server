package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/meadowboard/server/internal/assistant"
	"github.com/meadowboard/server/internal/auth"
	"github.com/meadowboard/server/internal/models"
	"github.com/meadowboard/server/internal/mutate"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
)

// Limits of an assistSetup request (specs/assistant.md, Request).
const (
	assistantMaxBodyBytes   = 256 << 10
	assistantMaxMessages    = 40
	assistantMaxMessageText = 8000
)

var assistantLocale = regexp.MustCompile(`^[A-Za-z]{2,8}(-[A-Za-z0-9]{1,8})*$`)

// assistantRequest is the body of POST /v1/assistant/setup.
type assistantRequest struct {
	Messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"messages"`
	Locale      string  `json:"locale"`
	ChangeSetID *string `json:"change_set_id"`
}

// invalid returns the JSON pointer of the first part of the request that
// doesn't fit AssistantSetupRequest, or "".
func (q assistantRequest) invalid() string {
	n := len(q.Messages)
	if n == 0 || n > assistantMaxMessages {
		return "/messages"
	}
	for i, m := range q.Messages {
		at := "/messages/" + strconv.Itoa(i)
		switch {
		case m.Role != "user" && m.Role != "assistant":
			return at + "/role"
		case (i == 0 || i == n-1) && m.Role != "user":
			return at + "/role"
		case m.Content == "" || utf8.RuneCountInString(m.Content) > assistantMaxMessageText:
			return at + "/content"
		}
	}
	if len(q.Locale) > 35 || !assistantLocale.MatchString(q.Locale) {
		return "/locale"
	}
	if q.ChangeSetID != nil && !isUUID(*q.ChangeSetID) {
		return "/change_set_id"
	}
	return ""
}

// Timing of an assistSetup request (specs/assistant.md, Limits).
const (
	assistantTimeout  = 120 * time.Second
	assistantTokenTTL = 5 * time.Minute
)

// assistantScopes are the scopes of the setup assistant's agent and of
// each token issued for it.
var assistantScopes = []string{"config:propose", "members:read", "projects:read"}

// ModelChatter asks a chat model for the next message. *models.Client
// implements it.
type ModelChatter interface {
	Chat(ctx context.Context, p models.Provider, req models.ChatRequest) (models.ChatResponse, error)
}

// SetMCP gives the API the server's MCP endpoint, which the setup
// assistant uses. Without it the assistant is unavailable.
func (a *API) SetMCP(h http.Handler) { a.mcp = h }

// assistSetup is POST /v1/assistant/setup (specs/assistant.md).
func (a *API) assistSetup(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireSessionAdmin(w, r)
	if !ok {
		return
	}
	if r.ContentLength > assistantMaxBodyBytes {
		writeProblem(w, r, a.opts.Messages, http.StatusRequestEntityTooLarge, "problem.too_large")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, assistantMaxBodyBytes)
	var q assistantRequest
	if !a.decodeJSONBody(w, r, &q, false) {
		return
	}
	if at := q.invalid(); at != "" {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", at)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ws, _ := WorkspaceFrom(r.Context())
	done := a.limits.startOne(w, r, a.opts.Messages, a.limits.assistant, ws.ID+"/"+p.Actor.ID)
	if done == nil {
		return
	}
	defer done()
	provider, ok, err := a.chatProvider(r.Context(), ws)
	if err != nil {
		a.internalError(w, r, "assistant: chat provider", err)
		return
	}
	if !ok || a.mcp == nil {
		writeProblem(w, r, a.opts.Messages, http.StatusConflict, "assistant.chat_unavailable")
		return
	}
	agent, err := a.setupAssistant(r.Context(), ws, p)
	if err != nil {
		a.internalError(w, r, "assistant: agent", err)
		return
	}
	if agent.Status != "active" {
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "assistant.agent_disabled")
		return
	}
	tok, err := auth.IssueToken(r.Context(), ws.DB, a.opts.Clock, a.opts.IDs, auth.IssueTokenRequest{
		ActorID: agent.ActorID, OnBehalfOfID: p.Actor.ID, Scopes: assistantScopes, TTL: assistantTokenTTL,
	})
	if err != nil {
		a.internalError(w, r, "assistant: issue token", err)
		return
	}
	defer func() {
		// Its own context, so a cancelled request still revokes.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
		defer cancel()
		if err := auth.RevokeAccessToken(ctx, ws.DB, a.opts.Clock, a.opts.IDs, tok.Token); err != nil {
			a.opts.Log.ErrorContext(ctx, "assistant: revoke token", "error", err)
		}
	}()
	// A turn may take longer than the server's write timeout.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(assistantTimeout + 10*time.Second))

	chatter := a.opts.Chat
	if chatter == nil {
		chatter = &models.Client{}
	}
	ctx, cancel := context.WithTimeout(r.Context(), assistantTimeout)
	defer cancel()
	in := assistant.Request{Locale: q.Locale}
	if q.ChangeSetID != nil {
		in.ChangeSetID = *q.ChangeSetID
	}
	for _, m := range q.Messages {
		in.Messages = append(in.Messages, assistant.Message{Role: m.Role, Content: m.Content})
	}
	started, providerCalls := time.Now(), 0
	res, err := assistant.Run(ctx, assistant.Deps{
		MCP: a.mcp,
		Chat: func(ctx context.Context, req models.ChatRequest) (models.ChatResponse, error) {
			providerCalls++
			at := time.Now()
			defer func() { a.opts.Metrics.assistantProviderCall(time.Since(at).Seconds()) }()
			return chatter.Chat(ctx, provider, req)
		},
		Token: tok.Token,
		Host:  r.Host,
		NewID: func() string { return a.opts.IDs.NewID().String() },
	}, in)
	var pe *assistant.ProviderError
	var te *assistant.TimeoutError
	outcome := "ok"
	switch {
	case errors.As(err, &pe):
		outcome = "provider_failed"
	case errors.As(err, &te) && r.Context().Err() != nil:
		outcome = "cancelled"
	case errors.As(err, &te):
		outcome = "timeout"
	case err != nil:
		outcome = "error"
	}
	// One line per request, without message text, tool arguments or
	// provider bodies (specs/assistant.md, Audit).
	a.opts.Metrics.assistant(outcome, res.ToolCalls)
	a.opts.Log.InfoContext(r.Context(), "assistant: request", "request_id", RequestIDFrom(r.Context()), "outcome", outcome,
		"tool_calls", res.ToolCalls, "provider_calls", providerCalls, "duration_ms", time.Since(started).Milliseconds())
	switch {
	case errors.As(err, &pe):
		a.opts.Log.WarnContext(r.Context(), "assistant: the chat model failed", "detail", pe.Err.Detail())
		a.assistantProblem(w, r, http.StatusBadGateway, "assistant.provider_failed", pe.Err.Detail(), pe.ChangeSetID)
		return
	case errors.As(err, &te):
		if r.Context().Err() != nil {
			return // the client went away
		}
		a.assistantProblem(w, r, http.StatusGatewayTimeout, "assistant.timeout", "", te.ChangeSetID)
		return
	case err != nil:
		a.internalError(w, r, "assistant: run", err)
		return
	}
	out := struct {
		Message     assistantMessageJSON `json:"message"`
		ChangeSetID *string              `json:"change_set_id,omitempty"`
		ToolCalls   int                  `json:"tool_calls"`
		Truncated   bool                 `json:"truncated"`
	}{Message: assistantMessageJSON{Role: "assistant", Content: res.Text}, ToolCalls: res.ToolCalls, Truncated: res.Truncated}
	if res.ChangeSetID != "" {
		out.ChangeSetID = &res.ChangeSetID
	}
	writeJSON(w, http.StatusOK, out)
}

type assistantMessageJSON struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// assistantProblem writes a problem with the change_set_id extension
// member when the turn had saved a draft.
func (a *API) assistantProblem(w http.ResponseWriter, r *http.Request, status int, reason, detail, changeSetID string) {
	if changeSetID == "" {
		writeProblemDetail(w, r, a.opts.Messages, status, reason, detail)
		return
	}
	p := struct {
		Problem
		ChangeSetID string `json:"change_set_id"`
	}{Problem{Type: problemTypeBase + reason, Title: a.opts.Messages.Message(r.Header.Get("Accept-Language"), reason), Status: status, Detail: detail, ReasonKey: reason}, changeSetID}
	if id := RequestIDFrom(r.Context()); id != "" {
		p.Instance = "urn:uuid:" + id
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Content-Language", "en")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(p)
}

// chatProvider returns the workspace's chat provider with its key, and
// false when there is none or its key can't be opened.
func (a *API) chatProvider(ctx context.Context, ws Workspace) (models.Provider, bool, error) {
	providers, err := ws.DB.ListModelProviders(ctx)
	if err != nil {
		return models.Provider{}, false, err
	}
	sp, ok := providers[models.RoleChat]
	if !ok {
		return models.Provider{}, false, nil
	}
	p := models.Provider{Role: sp.Role, Kind: sp.Kind, BaseURL: sp.BaseURL, Model: sp.Model}
	if sp.APIKeyRef != nil {
		if a.opts.SecretKey == nil {
			return models.Provider{}, false, nil
		}
		plain, err := a.opts.SecretKey.Open(*sp.APIKeyRef, models.KeyPurpose(ws.ID, sp.Role))
		if err != nil {
			return models.Provider{}, false, nil
		}
		p.APIKey = plain
	}
	return p, true, nil
}

// setupAssistant returns the caller's setup-assistant agent, creating it
// through createAgent on their first request (specs/assistant.md,
// Identity).
func (a *API) setupAssistant(ctx context.Context, ws Workspace, p Principal) (store.AgentListing, error) {
	const kind = "setup_assistant"
	agent, err := ws.DB.BuiltinAgent(ctx, p.Actor.ID, kind)
	if !errors.Is(err, store.ErrNotFound) {
		return agent, err
	}
	settings, err := ws.DB.Settings(ctx)
	if err != nil {
		return agent, err
	}
	catalog, err := spec.Mutations()
	if err != nil {
		return agent, err
	}
	args, err := json.Marshal(map[string]any{
		"agent_id":       a.opts.IDs.NewID().String(),
		"display_name":   a.opts.Messages.Message(settings.DefaultLocale, "assistant.setup.agent_name"),
		"autonomy_level": "propose",
		"granted_scopes": assistantScopes,
	})
	if err != nil {
		return agent, err
	}
	caller := mutate.Caller{Actor: p.Actor, Viewer: p.Viewer(a.opts.Clock.Now()), BuiltinAgent: kind}
	ex := a.executor(ws, catalog)
	res, err := ex.Submit(ctx, caller, mutate.Request{
		ClientMutationID: a.opts.IDs.NewID().String(), Name: "createAgent", Version: 1, Args: args,
	})
	if err != nil {
		return agent, err
	}
	// A concurrent first request may have created it instead.
	agent, err = ws.DB.BuiltinAgent(ctx, p.Actor.ID, kind)
	if errors.Is(err, store.ErrNotFound) {
		return agent, errors.New("assistant: createAgent " + res.Status + " " + res.ReasonKey)
	}
	return agent, err
}
