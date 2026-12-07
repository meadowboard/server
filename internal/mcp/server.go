package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/meadowboard/server/internal/apiclient"
)

// protocolVersions are the MCP revisions the server speaks, newest first
// (specs/mcp.md, Transport).
var protocolVersions = []string{"2025-11-25", "2025-06-18"}

// maxRequestBytes bounds a JSON-RPC message.
const maxRequestBytes = 4 << 20

// Server is the remote MCP server at /mcp. It answers with the public API:
// every tool call is a request to API, made with the caller's own
// credentials.
type Server struct {
	api     http.Handler
	version string
	tools   *catalog
}

// New returns the MCP server for the OpenAPI document openapi, calling api,
// the handler of the public API. version is reported as the server version.
func New(api http.Handler, openapi []byte, version string) (*Server, error) {
	c, err := loadCatalog(openapi)
	if err != nil {
		return nil, err
	}
	return &Server{api: api, version: version, tools: c}, nil
}

// JSON-RPC 2.0 messages.
type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// JSON-RPC error codes.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
)

// ServeHTTP implements the Streamable HTTP transport. The server answers
// every request with one JSON response and offers no server-initiated
// stream, so GET and DELETE are not allowed.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// A browser page on another site must not reach the server through the
	// user's network (DNS rebinding).
	if origin := r.Header.Get("Origin"); origin != "" {
		if u, err := url.Parse(origin); err != nil || u.Host != r.Host {
			http.Error(w, "origin not allowed", http.StatusForbidden)
			return
		}
	}
	if v := r.Header.Get("MCP-Protocol-Version"); v != "" && !slices.Contains(protocolVersions, v) {
		http.Error(w, "unsupported MCP-Protocol-Version", http.StatusBadRequest)
		return
	}
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		w.Header().Set("WWW-Authenticate", bearerChallenge(r, ""))
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	if err != nil {
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return
	}
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeRPC(w, rpcResponse{ID: json.RawMessage("null"), Error: &rpcError{codeParseError, "parse error"}})
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		writeRPC(w, rpcResponse{ID: idOrNull(req.ID), Error: &rpcError{codeInvalidRequest, "invalid request"}})
		return
	}
	if len(req.ID) == 0 {
		// A notification, such as notifications/initialized: nothing to
		// answer.
		w.WriteHeader(http.StatusAccepted)
		return
	}

	c := s.client(r)
	result, rerr := s.dispatch(r.Context(), c, req)
	if errors.Is(rerr.err, errUnauthorized) {
		w.Header().Set("WWW-Authenticate", bearerChallenge(r, "invalid_token"))
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	resp := rpcResponse{ID: req.ID, Result: result}
	if rerr.err != nil {
		resp = rpcResponse{ID: req.ID, Error: &rpcError{rerr.code, rerr.err.Error()}}
	}
	writeRPC(w, resp)
}

func idOrNull(id json.RawMessage) json.RawMessage {
	if len(id) == 0 {
		return json.RawMessage("null")
	}
	return id
}

func writeRPC(w http.ResponseWriter, resp rpcResponse) {
	resp.JSONRPC = "2.0"
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(resp)
}

// callError is a JSON-RPC error, or with errUnauthorized an HTTP 401.
type callError struct {
	code int
	err  error
}

var errUnauthorized = errors.New("unauthorized")

func (s *Server) dispatch(ctx context.Context, c *apiclient.ClientWithResponses, req rpcRequest) (any, callError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := protocolVersions[0]
		if slices.Contains(protocolVersions, p.ProtocolVersion) {
			version = p.ProtocolVersion
		}
		if _, err := s.caller(ctx, c); err != nil {
			return nil, callError{codeInternalError, err}
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": true}, "prompts": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "meadowboard", "version": s.version},
		}, callError{}
	case "ping":
		return map[string]any{}, callError{}
	case "tools/list":
		who, err := s.caller(ctx, c)
		if err != nil {
			return nil, callError{codeInternalError, err}
		}
		tools := s.list(who)
		apps, err := s.appTools(ctx, c)
		if err != nil {
			return nil, callError{codeInternalError, err}
		}
		return map[string]any{"tools": append(tools, apps...)}, callError{}
	case "prompts/list":
		if _, err := s.caller(ctx, c); err != nil {
			return nil, callError{codeInternalError, err}
		}
		return map[string]any{"prompts": []map[string]any{setupWorkspace}}, callError{}
	case "prompts/get":
		var p struct {
			Name      string            `json:"name"`
			Arguments map[string]string `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
			return nil, callError{codeInvalidParams, errors.New("invalid params")}
		}
		if _, err := s.caller(ctx, c); err != nil {
			return nil, callError{codeInternalError, err}
		}
		res, err := getPrompt(p.Name, p.Arguments)
		if err != nil {
			return nil, callError{codeInvalidParams, err}
		}
		return res, callError{}
	case "tools/call":
		var p struct {
			Name      string                     `json:"name"`
			Arguments map[string]json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
			return nil, callError{codeInvalidParams, errors.New("invalid params")}
		}
		if t, ok := s.tools.reads[p.Name]; ok {
			res, err := s.callRead(ctx, c, t, p.Arguments)
			if err != nil {
				return nil, callError{codeInternalError, err}
			}
			return res, callError{}
		}
		if t, ok := s.tools.mutations[p.Name]; ok {
			who, err := s.caller(ctx, c)
			if err != nil {
				return nil, callError{codeInternalError, err}
			}
			if !slices.Contains(t.Actors, who.Actor.Kind) {
				return nil, callError{codeInvalidParams, fmt.Errorf("unknown tool %q", p.Name)}
			}
			res, err := s.callMutation(ctx, c, t, p.Arguments)
			if err != nil {
				return nil, callError{codeInternalError, err}
			}
			return res, callError{}
		}
		if strings.Contains(p.Name, "__") {
			res, found, err := s.callAppTool(ctx, c, p.Name, p.Arguments)
			if err != nil {
				return nil, callError{codeInternalError, err}
			}
			if found {
				return res, callError{}
			}
		}
		return nil, callError{codeInvalidParams, fmt.Errorf("unknown tool %q", p.Name)}
	default:
		return nil, callError{codeMethodNotFound, fmt.Errorf("method %q not found", req.Method)}
	}
}

// client returns the public API client that acts with the request's
// credentials, on the request's workspace host.
func (s *Server) client(r *http.Request) *apiclient.ClientWithResponses {
	auth := r.Header.Get("Authorization")
	host, remote := r.Host, r.RemoteAddr
	c, _ := apiclient.NewClientWithResponses("http://"+host+"/v1",
		apiclient.WithHTTPClient(handlerDoer{h: s.api, remoteAddr: remote}),
		apiclient.WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", auth)
			req.Host = host
			return nil
		}))
	return c
}

// handlerDoer sends API requests to the API handler in this process, so a
// tool call is an ordinary public API request without a network hop.
type handlerDoer struct {
	h          http.Handler
	remoteAddr string
}

func (d handlerDoer) Do(req *http.Request) (*http.Response, error) {
	req.RemoteAddr = d.remoteAddr
	req.RequestURI = req.URL.RequestURI()
	rec := &recorder{header: http.Header{}, status: http.StatusOK}
	d.h.ServeHTTP(rec, req)
	return &http.Response{
		StatusCode: rec.status, Status: http.StatusText(rec.status), Header: rec.header,
		Body: io.NopCloser(bytes.NewReader(rec.body.Bytes())), ContentLength: int64(rec.body.Len()), Request: req,
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
	}, nil
}

// recorder is the ResponseWriter of an in-process API request.
type recorder struct {
	header      http.Header
	status      int
	wroteHeader bool
	body        bytes.Buffer
}

func (r *recorder) Header() http.Header { return r.header }

func (r *recorder) WriteHeader(status int) {
	if !r.wroteHeader {
		r.status, r.wroteHeader = status, true
	}
}

func (r *recorder) Write(b []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	return r.body.Write(b)
}

// caller is who the request's token acts as.
type caller struct {
	Actor  struct{ Kind string } `json:"actor"`
	Scopes []string              `json:"scopes"`
}

func (s *Server) caller(ctx context.Context, c *apiclient.ClientWithResponses) (caller, error) {
	resp, err := c.GetMe(ctx)
	if err != nil {
		return caller{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return caller{}, errUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		return caller{}, fmt.Errorf("whoami: status %d", resp.StatusCode)
	}
	var who caller
	if err := json.NewDecoder(resp.Body).Decode(&who); err != nil {
		return caller{}, err
	}
	return who, nil
}

// newMutationID returns a UUIDv7 for a call that brought none.
func newMutationID() string {
	return uuid.Must(uuid.NewV7()).String()
}

// bearerChallenge is the WWW-Authenticate value of a 401, pointing MCP
// clients at the resource's metadata so they can find where to sign in
// (specs/auth.md, Discovery). errorCode is "" or an RFC 6750 error.
func bearerChallenge(r *http.Request, errorCode string) string {
	v := `Bearer realm="meadowboard", resource_metadata="https://` + r.Host + `/.well-known/oauth-protected-resource/mcp"`
	if errorCode != "" {
		v += `, error="` + errorCode + `"`
	}
	return v
}
