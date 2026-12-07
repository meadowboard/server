package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/meadowboard/server/internal/metrics"
)

// streamClient is a test client of the sync stream.
type streamClient struct {
	t *testing.T
	c *websocket.Conn
}

type serverMessage struct {
	Type             string          `json:"type"`
	HeadSeq          int64           `json:"head_seq"`
	Heartbeat        int             `json:"heartbeat_seconds"`
	Event            json.RawMessage `json:"event"`
	ClientMutationID string          `json:"client_mutation_id"`
	Result           struct {
		Status            string `json:"status"`
		Seq               int64  `json:"seq"`
		ReasonKey         string `json:"reason_key"`
		RetryAfterSeconds int    `json:"retry_after_seconds"`
	} `json:"result"`
	Presence  presenceJSON `json:"presence"`
	Nonce     string       `json:"nonce"`
	ReasonKey string       `json:"reason_key"`
}

// eventSummary is "type subject-id" of an event message.
func (m serverMessage) eventSummary() string {
	var e struct {
		Type    string `json:"type"`
		Subject struct {
			ID string `json:"id"`
		} `json:"subject"`
	}
	_ = json.Unmarshal(m.Event, &e)
	return e.Type + " " + e.Subject.ID
}

// dialStream opens a stream, or returns the HTTP status that refused it.
func dialStream(t *testing.T, srv *httptest.Server, token, query string, subprotocols ...string) (*streamClient, int) {
	t.Helper()
	if subprotocols == nil {
		subprotocols = []string{syncSubprotocol}
	}
	h := http.Header{}
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/v1/sync/stream?"+query,
		&websocket.DialOptions{HTTPHeader: h, Subprotocols: subprotocols})
	if err != nil {
		if resp == nil {
			t.Fatalf("dial: %v", err)
		}
		return nil, resp.StatusCode
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	return &streamClient{t: t, c: c}, http.StatusSwitchingProtocols
}

func (s *streamClient) send(msg any) {
	s.t.Helper()
	raw, _ := json.Marshal(msg)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.c.Write(ctx, websocket.MessageText, raw); err != nil {
		s.t.Fatalf("write: %v", err)
	}
}

// next returns the next message, or fails after a timeout.
func (s *streamClient) next() serverMessage {
	s.t.Helper()
	m, err := s.read(5 * time.Second)
	if err != nil {
		s.t.Fatalf("read: %v", err)
	}
	return m
}

func (s *streamClient) read(timeout time.Duration) (serverMessage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_, raw, err := s.c.Read(ctx)
	if err != nil {
		return serverMessage{}, err
	}
	var m serverMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		s.t.Fatalf("decode %s: %v", raw, err)
	}
	return m, nil
}

// events reads event messages until one about subject arrives, and
// returns every event read.
func (s *streamClient) eventsUntil(subject string) []string {
	s.t.Helper()
	var got []string
	for range 100 {
		m := s.next()
		if m.Type != "event" {
			s.t.Fatalf("got %q, want events until %s", m.Type, subject)
		}
		got = append(got, m.eventSummary())
		if strings.HasSuffix(got[len(got)-1], " "+subject) {
			return got
		}
	}
	s.t.Fatalf("no event about %s", subject)
	return nil
}

func newStreamEnv(t *testing.T) (*itemsEnv, *httptest.Server) {
	t.Helper()
	env := newItemsEnv(t)
	srv := httptest.NewServer(env.api)
	t.Cleanup(srv.Close)
	return env, srv
}

func TestSyncStream_RefusedBeforeTheUpgrade(t *testing.T) {
	env, srv := newStreamEnv(t)
	token := env.issue(t, testHumanID, "", "items:read")
	scope := "scope=" + newProject
	tests := []struct {
		name         string
		token, query string
		subprotocols []string
		status       int
	}{
		{"no credentials", "", "after=0&" + scope, nil, http.StatusUnauthorized},
		{"no subprotocol", token, "after=0&" + scope, []string{"other"}, http.StatusBadRequest},
		{"no cursor", token, scope, nil, http.StatusBadRequest},
		{"no scope", token, "after=0", nil, http.StatusBadRequest},
		{"bad scope", token, "after=0&scope=web", nil, http.StatusBadRequest},
		{"invisible project", token, "after=0&scope=" + newProject + "," + otherProject, nil, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, status := dialStream(t, srv, tt.token, tt.query, tt.subprotocols...); status != tt.status {
				t.Fatalf("status = %d, want %d", status, tt.status)
			}
		})
	}

	env.clock.Advance(31 * 24 * time.Hour)
	token = env.issue(t, testHumanID, "", "items:read")
	if _, status := dialStream(t, srv, token, "after=0&"+scope); status != http.StatusGone {
		t.Fatalf("old cursor: status = %d, want 410", status)
	}
}

// TestSyncStream_EventsResultsAndFiltering checks the order of events and
// results, and that a stream never carries an event its caller may not
// see.
func TestSyncStream_EventsResultsAndFiltering(t *testing.T) {
	env, srv := newStreamEnv(t)
	writer := env.issue(t, testHumanID, "", "projects:read", "items:read", "items:write", "confidential:read")
	reader := env.issue(t, testHumanID, "", "projects:read", "items:read")
	a, _ := dialStream(t, srv, writer, "after=0&scope="+newProject)
	b, _ := dialStream(t, srv, reader, "after=0&scope="+newProject)
	for _, s := range []*streamClient{a, b} {
		if m := s.next(); m.Type != "ready" || m.HeadSeq < 1 || m.Heartbeat != 30 {
			t.Fatalf("first message = %+v", m)
		}
		s.eventsUntil(newProject) // the project's creation
	}

	id := mutationID(900)
	a.send(map[string]any{"type": "mutation", "mutation": map[string]any{"client_mutation_id": id, "name": "createItem", "version": 1,
		"args": map[string]any{"item_id": item1, "project_id": newProject, "title": "secret", "confidential": true}}})
	if got := a.eventsUntil(item1); got[len(got)-1] != "item.created "+item1 {
		t.Fatalf("events = %v", got)
	}
	if m := a.next(); m.Type != "result" || m.ClientMutationID != id || m.Result.Status != "applied" || m.Result.Seq < 1 {
		t.Fatalf("result = %+v", m)
	}
	// Resending returns the stored result without new events.
	a.send(map[string]any{"type": "mutation", "mutation": map[string]any{"client_mutation_id": id, "name": "createItem", "version": 1,
		"args": map[string]any{"item_id": item1, "project_id": newProject, "title": "secret", "confidential": true}}})
	if m := a.next(); m.Type != "result" || m.Result.Status != "applied" {
		t.Fatalf("resent result = %+v", m)
	}
	a.send(map[string]any{"type": "mutation", "mutation": map[string]any{"client_mutation_id": mutationID(901), "name": "noSuchMutation", "version": 1, "args": map[string]any{}}})
	if m := a.next(); m.Type != "result" || m.Result.Status != "rejected" || m.Result.ReasonKey != "mutation.unknown" {
		t.Fatalf("rejected result = %+v", m)
	}
	// Only a signed-in person's client may submit for an app.
	a.send(map[string]any{"type": "mutation", "mutation": map[string]any{"client_mutation_id": mutationID(903), "name": "createItem", "version": 1,
		"via_app": testAgentID, "args": map[string]any{"item_id": item3, "project_id": newProject, "title": "from an app"}}})
	if m := a.next(); m.Type != "result" || m.Result.Status != "rejected" || m.Result.ReasonKey != "permission.denied" {
		t.Fatalf("via_app result = %+v", m)
	}

	// A change made over HTTP reaches both streams; the confidential item
	// never reaches the reader.
	decodeResult(t, env.mutate(t, writer, map[string]any{"client_mutation_id": mutationID(902), "name": "createItem", "version": 1,
		"args": map[string]any{"item_id": item2, "project_id": newProject, "title": "open"}}))
	if got := a.eventsUntil(item2); len(got) != 1 {
		t.Fatalf("writer events = %v", got)
	}
	if got := b.eventsUntil(item2); len(got) != 1 || got[0] != "item.created "+item2 {
		t.Fatalf("reader events = %v, want only the open item", got)
	}

	b.send(map[string]any{"type": "ping", "nonce": "n1"})
	if m := b.next(); m.Type != "pong" || m.Nonce != "n1" {
		t.Fatalf("pong = %+v", m)
	}
}

func TestSyncStream_Presence(t *testing.T) {
	env, srv := newStreamEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "open"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "secret", "confidential": true}))
	head, _ := env.db.HeadSeq(context.Background())
	query := fmt.Sprintf("after=%d&scope=%s", head, newProject)
	a, _ := dialStream(t, srv, env.issue(t, testHumanID, "", "items:read", "confidential:read"), query)
	b, _ := dialStream(t, srv, env.issue(t, testAgentID, "", "items:read"), query)
	a.next()
	b.next()

	field := "title"
	a.send(map[string]any{"type": "presence", "item_id": item2, "state": "viewing"})
	a.send(map[string]any{"type": "ping", "nonce": "sync"})
	a.next() // the server has handled the presence
	env.clock.Advance(time.Second)
	a.send(map[string]any{"type": "presence", "item_id": item1, "state": "editing", "field": field})
	m := b.next()
	if m.Type != "presence" || m.Presence.ItemID != item1 || m.Presence.ActorID != testHumanID || m.Presence.State != "editing" ||
		m.Presence.Field == nil || *m.Presence.Field != field || !m.Presence.ExpiresAt.Equal(env.clock.Now().Add(30*time.Second)) {
		t.Fatalf("presence = %+v, want only the open item", m)
	}
	// A second presence within a second is dropped.
	a.send(map[string]any{"type": "presence", "item_id": item1, "state": "idle"})
	b.send(map[string]any{"type": "ping", "nonce": "after"})
	if m := b.next(); m.Type != "pong" {
		t.Fatalf("got %+v, want the dropped presence to stay dropped", m)
	}
	if m, err := a.read(200 * time.Millisecond); err == nil {
		t.Fatalf("sender got its own presence back: %+v", m)
	}
}

func TestSyncStream_Closes(t *testing.T) {
	env, srv := newStreamEnv(t)
	token := env.issue(t, testHumanID, "", "items:read")
	query := "after=0&scope=" + newProject

	t.Run("malformed frame", func(t *testing.T) {
		s, _ := dialStream(t, srv, token, query)
		s.next()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.c.Write(ctx, websocket.MessageText, []byte("{not json"))
		wantClose(t, s, closeProtocolError, "problem.bad_request")
	})

	t.Run("signed out", func(t *testing.T) {
		defer func(d time.Duration) { streamHeartbeat = d }(streamHeartbeat)
		streamHeartbeat = 100 * time.Millisecond
		s, _ := dialStream(t, srv, token, query)
		s.next()
		env.clock.Advance(2 * time.Hour) // the token expires
		wantClose(t, s, closeUnauthorized, "problem.unauthorized")
	})
}

// wantClose reads until the stream closes, and checks that an error
// message with reasonKey came first and the close code is code.
// TestSyncStream_DefersMutationsOverTheRateLimit checks the transient
// answer to a mutation over the rate limit: a rejected result with
// retry_after_seconds that stores nothing, and the same answer to every
// later mutation until the deferred one is resent, so queue order holds.
func TestSyncStream_DefersMutationsOverTheRateLimit(t *testing.T) {
	env, srv := newStreamEnv(t)
	env.api.limits = newRateLimiter(env.clock, RateLimits{Mutations: 1})
	token := env.issue(t, testHumanID, "", "items:read")
	s, _ := dialStream(t, srv, token, "after=0&scope="+newProject)
	s.next()
	send := func(n int) serverMessage {
		t.Helper()
		s.send(map[string]any{"type": "mutation", "mutation": map[string]any{"client_mutation_id": mutationID(n), "name": "noSuchMutation", "version": 1, "args": map[string]any{}}})
		for {
			if m := s.next(); m.Type == "result" {
				if m.ClientMutationID != mutationID(n) {
					t.Fatalf("result for %s, want %s", m.ClientMutationID, mutationID(n))
				}
				return m
			}
		}
	}
	limited := func(m serverMessage, maxWait int) {
		t.Helper()
		if m.Result.Status != "rejected" || m.Result.ReasonKey != "problem.rate_limited" || m.Result.RetryAfterSeconds < 1 || m.Result.RetryAfterSeconds > maxWait {
			t.Fatalf("result = %+v, want problem.rate_limited within %ds", m.Result, maxWait)
		}
	}

	if m := send(950); m.Result.ReasonKey != "mutation.unknown" {
		t.Fatalf("first mutation: %+v", m.Result)
	}
	limited(send(951), 60) // over the limit: deferred
	env.clock.Advance(time.Minute)
	limited(send(952), 60) // a token is free again, but 951 goes first

	// Resending the deferred mutation runs it: nothing was stored for it.
	if m := send(951); m.Result.ReasonKey != "mutation.unknown" {
		t.Fatalf("resent mutation: %+v", m.Result)
	}
	limited(send(952), 60) // now 952 is over the limit itself
	env.clock.Advance(time.Minute)
	if m := send(952); m.Result.ReasonKey != "mutation.unknown" {
		t.Fatalf("resent mutation: %+v", m.Result)
	}
}

func wantClose(t *testing.T, s *streamClient, code websocket.StatusCode, reasonKey string) {
	t.Helper()
	var last serverMessage
	for range 100 {
		m, err := s.read(5 * time.Second)
		if err != nil {
			if got := websocket.CloseStatus(err); got != code {
				t.Fatalf("close = %v (%v), want %d", got, err, code)
			}
			if last.Type != "error" || last.ReasonKey != reasonKey {
				t.Fatalf("last message = %+v, want error %s", last, reasonKey)
			}
			return
		}
		last = m
	}
	t.Fatal("stream did not close")
}

// TestSyncStream_WokenByMutationsAndCounted checks that a mutation made
// over HTTP in this process reaches open streams without waiting for the
// head poll, and that open streams are counted.
func TestSyncStream_WokenByMutationsAndCounted(t *testing.T) {
	env, srv := newStreamEnv(t)
	env.api.streams.mu.Lock()
	env.api.streams.pollEvery = time.Hour
	env.api.streams.mu.Unlock()
	reg := metrics.NewRegistry()
	env.api.opts.Metrics = NewMetrics(reg, "test")
	token := env.issue(t, testHumanID, "", "projects:read", "items:read", "items:write")
	head, _ := env.db.HeadSeq(context.Background())
	s, _ := dialStream(t, srv, token, fmt.Sprintf("after=%d&scope=%s", head, newProject))
	s.next()

	var text bytes.Buffer
	_ = reg.WriteText(&text)
	if !strings.Contains(text.String(), "meadowboard_sync_connections 1\n") {
		t.Fatalf("metrics:\n%s", text.String())
	}
	decodeResult(t, env.mutate(t, token, map[string]any{"client_mutation_id": mutationID(910), "name": "createItem", "version": 1,
		"args": map[string]any{"item_id": item1, "project_id": newProject, "title": "from HTTP"}}))
	if got := s.eventsUntil(item1); len(got) != 1 {
		t.Fatalf("events = %v", got)
	}
}
