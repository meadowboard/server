package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/meadowboard/server/internal/mutate"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// The sync stream (specs/sync/stream.md).
const (
	syncSubprotocol    = "meadowboard.sync.v1"
	maxStreamFrame     = 1 << 20
	maxStreamScope     = 200
	streamEventBatch   = 500
	presenceTTL        = 30 * time.Second
	presenceMinGap     = time.Second
	closeUnauthorized  = websocket.StatusCode(4001)
	closeScopeRevoked  = websocket.StatusCode(4003)
	closeProtocolError = websocket.StatusCode(4009)
)

// streamHeartbeat is how often the server pings a stream and checks that
// its caller is still signed in and may still see its scope.
var streamHeartbeat = 30 * time.Second

type presenceJSON struct {
	ActorID   string    `json:"actor_id"`
	ItemID    string    `json:"item_id"`
	State     string    `json:"state"`
	Field     *string   `json:"field"`
	ExpiresAt time.Time `json:"expires_at"`
}

type streamResultJSON struct {
	Status     string          `json:"status"`
	Seq        int64           `json:"seq,omitempty"`
	ProposalID string          `json:"proposal_id,omitempty"`
	ReasonKey  string          `json:"reason_key,omitempty"`
	Current    json.RawMessage `json:"current,omitempty"`
	// RetryAfterSeconds comes with problem.rate_limited: the client resends
	// the mutation after this many seconds (specs/mutations/README.md,
	// Transient answers).
	RetryAfterSeconds int `json:"retry_after_seconds,omitempty"`
}

// clientMessage is any frame a client sends; Type says which fields apply.
type clientMessage struct {
	Type     string          `json:"type"`
	Mutation json.RawMessage `json:"mutation"`
	ItemID   string          `json:"item_id"`
	State    string          `json:"state"`
	Field    *string         `json:"field"`
	Nonce    string          `json:"nonce"`
}

// closeError ends a stream with a close code, after an error message.
type closeError struct {
	code      websocket.StatusCode
	reasonKey string
}

func (e *closeError) Error() string { return "stream closed: " + e.reasonKey }

// streamConn is one open sync stream.
type streamConn struct {
	a          *API
	ws         Workspace
	r          *http.Request
	c          *websocket.Conn
	p          Principal
	scope      []string
	cursor     int64
	results    chan streamResult
	pongs      chan string
	presenceIn chan presenceJSON

	// deferred is the client_mutation_id of the mutation the server last
	// answered with problem.rate_limited, and deferUntil when it may be
	// resent. Until the client resends it, every other mutation gets the
	// same answer, so none runs ahead of it. Only the reader uses these.
	deferred   string
	deferUntil time.Time

	mu sync.Mutex // guards p, which the heartbeat refreshes
}

// streamResult is the result of a mutation the client sent.
type streamResult struct {
	ID     string
	Result streamResultJSON
}

func (sc *streamConn) principal() Principal {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.p
}

func (sc *streamConn) viewer() store.Viewer {
	return sc.principal().Viewer(sc.a.opts.Clock.Now())
}

// syncStream is GET /v1/sync/stream: the WebSocket upgrade. Problems that
// can be found before the upgrade are answered with an HTTP status.
func (a *API) syncStream(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	q := r.URL.Query()
	after, err := strconv.ParseInt(q.Get("after"), 10, 64)
	scope := strings.Split(q.Get("scope"), ",")
	if err != nil || after < 0 || q.Get("scope") == "" || len(scope) > maxStreamScope || !offersSubprotocol(r) {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return
	}
	for _, id := range scope {
		if !isUUID(id) {
			writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
			return
		}
	}
	ws, _ := WorkspaceFrom(r.Context())
	if ok, err := a.scopeVisible(r.Context(), ws, p, scope); err != nil {
		a.internalError(w, r, "sync stream scope", err)
		return
	} else if !ok {
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "problem.forbidden")
		return
	}
	if old, err := ws.DB.CursorOlderThan(r.Context(), after, a.replayCutoff()); err != nil {
		a.internalError(w, r, "sync cursor age", err)
		return
	} else if old {
		writeProblem(w, r, a.opts.Messages, http.StatusGone, "problem.cursor_too_old")
		return
	}

	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{syncSubprotocol}})
	if err != nil {
		return // Accept has answered the request
	}
	c.SetReadLimit(maxStreamFrame + 1) // the reader reports larger frames itself
	sc := &streamConn{a: a, ws: ws, r: r, c: c, p: p, scope: scope, cursor: after,
		results: make(chan streamResult), pongs: make(chan string, 8), presenceIn: make(chan presenceJSON, 64)}
	a.streams.join(ws, sc)
	defer a.streams.leave(ws.ID, sc)
	a.opts.Metrics.syncStream(1)
	defer a.opts.Metrics.syncStream(-1)

	// One goroutine reads, this one writes every frame. The reader's
	// context is cancelled only after the close below, because cancelling
	// a read closes the connection without a code.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	readErr := make(chan error, 1)
	go func() { readErr <- sc.read(ctx) }()
	err = sc.serve(ctx, readErr)
	var ce *closeError
	switch {
	case errors.As(err, &ce):
		_ = sc.write(r.Context(), map[string]any{"type": "error", "reason_key": ce.reasonKey})
		_ = c.Close(ce.code, ce.reasonKey)
	case websocket.CloseStatus(err) != -1 || r.Context().Err() != nil:
		_ = c.CloseNow()
	case err != nil:
		a.opts.Log.ErrorContext(r.Context(), "sync stream", "err", err)
		_ = c.Close(websocket.StatusInternalError, "")
	default:
		_ = c.Close(websocket.StatusNormalClosure, "")
	}
}

// offersSubprotocol reports whether the client asked for the sync
// subprotocol.
func offersSubprotocol(r *http.Request) bool {
	for _, h := range r.Header.Values("Sec-WebSocket-Protocol") {
		for p := range strings.SplitSeq(h, ",") {
			if strings.TrimSpace(p) == syncSubprotocol {
				return true
			}
		}
	}
	return false
}

// scopeVisible reports whether the caller may see every project of the
// scope.
func (a *API) scopeVisible(ctx context.Context, ws Workspace, p Principal, scope []string) (bool, error) {
	v := p.Viewer(a.opts.Clock.Now())
	for _, id := range scope {
		if _, err := ws.DB.GetProject(ctx, v, id); errors.Is(err, store.ErrNotFound) {
			return false, nil
		} else if err != nil {
			return false, err
		}
	}
	return true, nil
}

// serve writes to the stream until the reader stops or an error ends it.
func (sc *streamConn) serve(ctx context.Context, readErr <-chan error) error {
	head, err := sc.ws.DB.HeadSeq(ctx)
	if err != nil {
		return err
	}
	if err := sc.write(ctx, map[string]any{"type": "ready", "head_seq": head, "heartbeat_seconds": int(streamHeartbeat / time.Second)}); err != nil {
		return err
	}
	heartbeat := time.NewTicker(streamHeartbeat)
	defer heartbeat.Stop()
	for {
		// Take the wake-up channel before reading, so a change committed
		// while the events are read still wakes the stream.
		changed := sc.a.streams.changes(sc.ws.ID)
		if err := sc.deliverEvents(ctx); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-readErr:
			return err
		case <-changed:
		case res := <-sc.results:
			// The mutation's events are in the log: send them first.
			if err := sc.deliverEvents(ctx); err != nil {
				return err
			}
			if err := sc.write(ctx, map[string]any{"type": "result", "client_mutation_id": res.ID, "result": res.Result}); err != nil {
				return err
			}
		case nonce := <-sc.pongs:
			if err := sc.write(ctx, map[string]any{"type": "pong", "nonce": nonce}); err != nil {
				return err
			}
		case pr := <-sc.presenceIn:
			if err := sc.forwardPresence(ctx, pr); err != nil {
				return err
			}
		case <-heartbeat.C:
			if err := sc.heartbeat(ctx); err != nil {
				return err
			}
		}
	}
}

// deliverEvents sends every event after the cursor that the caller may
// see, in seq order.
func (sc *streamConn) deliverEvents(ctx context.Context) error {
	for {
		events, next, err := sc.ws.DB.VisibleEventsAfter(ctx, sc.viewer(), sc.cursor, streamEventBatch)
		if err != nil {
			return err
		}
		for _, e := range events {
			if err := sc.write(ctx, map[string]any{"type": "event", "event": wire.FromEvent(sc.ws.ID, e)}); err != nil {
				return err
			}
		}
		sc.cursor = next
		if len(events) < streamEventBatch {
			return nil
		}
	}
}

// heartbeat pings the client and checks that the caller is still signed
// in and may still see the scope.
func (sc *streamConn) heartbeat(ctx context.Context) error {
	pingCtx, cancel := context.WithTimeout(ctx, streamHeartbeat)
	defer cancel()
	if err := sc.c.Ping(pingCtx); err != nil {
		return err
	}
	p, err := sc.a.principalFromBearer(sc.r)
	if errors.Is(err, errUnauthenticated) {
		return &closeError{closeUnauthorized, "problem.unauthorized"}
	}
	if err != nil {
		return err
	}
	sc.mu.Lock()
	sc.p = p
	sc.mu.Unlock()
	if ok, err := sc.a.scopeVisible(ctx, sc.ws, p, sc.scope); err != nil {
		return err
	} else if !ok {
		return &closeError{closeScopeRevoked, "problem.forbidden"}
	}
	return nil
}

// forwardPresence sends another viewer's presence when the caller may see
// the item.
func (sc *streamConn) forwardPresence(ctx context.Context, pr presenceJSON) error {
	if _, err := sc.ws.DB.GetItem(ctx, sc.viewer(), pr.ItemID); errors.Is(err, store.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	return sc.write(ctx, map[string]any{"type": "presence", "presence": pr})
}

func (sc *streamConn) write(ctx context.Context, msg any) error {
	raw, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return sc.c.Write(ctx, websocket.MessageText, raw)
}

// read handles the client's frames in order until the connection ends.
// Mutations are applied one at a time, so a client can't have more than
// one without a result.
func (sc *streamConn) read(ctx context.Context) error {
	var lastPresence time.Time
	for {
		typ, rd, err := sc.c.Reader(ctx)
		if err != nil {
			return err
		}
		raw, err := io.ReadAll(io.LimitReader(rd, maxStreamFrame+1))
		if err != nil {
			return err
		}
		if typ != websocket.MessageText || len(raw) > maxStreamFrame {
			return &closeError{closeProtocolError, "problem.bad_request"}
		}
		var m clientMessage
		if err := json.Unmarshal(raw, &m); err != nil || m.Type == "" {
			return &closeError{closeProtocolError, "problem.bad_request"}
		}
		switch m.Type {
		case "mutation":
			if err := sc.mutation(ctx, m.Mutation); err != nil {
				return err
			}
		case "presence":
			now := sc.a.opts.Clock.Now()
			if now.Sub(lastPresence) < presenceMinGap {
				continue // at most one per second; extra messages are dropped
			}
			lastPresence = now
			if err := sc.presence(ctx, m, now); err != nil {
				return err
			}
		case "ping":
			if len(m.Nonce) > 64 {
				return &closeError{closeProtocolError, "problem.bad_request"}
			}
			select {
			case sc.pongs <- m.Nonce:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

// mutation applies one mutation and hands its result to the writer.
func (sc *streamConn) mutation(ctx context.Context, raw json.RawMessage) error {
	var req mutate.Request
	if err := json.Unmarshal(raw, &req); err != nil {
		return &closeError{closeProtocolError, "problem.bad_request"}
	}
	if !isUUID(req.ClientMutationID) {
		return &closeError{closeProtocolError, "problem.bad_request"}
	}
	a, p := sc.a, sc.principal()
	var res streamResultJSON
	if wait, limited := sc.deferral(req.ClientMutationID); limited {
		a.opts.Metrics.limited(a.limits.mutations.name)
		res = streamResultJSON{Status: "rejected", ReasonKey: "problem.rate_limited", RetryAfterSeconds: retryAfterSeconds(wait)}
	} else if len(req.Args) == 0 {
		res = streamResultJSON{Status: "rejected", ReasonKey: "mutation.args_invalid"}
	} else {
		catalog, err := spec.Mutations()
		if err != nil {
			return err
		}
		ex := a.executor(sc.ws, catalog)
		p, rej, err := a.viaApp(ctx, sc.ws, p, req.ViaApp)
		if err != nil {
			return err
		}
		r := mutate.Result{Status: "rejected"}
		if rej != nil {
			r.ReasonKey = rej.ReasonKey
		} else if r, err = ex.Submit(ctx, mutate.Caller{Actor: p.Actor, Viewer: p.Viewer(a.opts.Clock.Now())}, req); err != nil {
			return err
		}
		_, known := catalog.Lookup(req.Name)
		a.opts.Metrics.mutation(req.Name, r.Status, known)
		res = streamResultJSON{Status: r.Status, Seq: r.Seq, ProposalID: r.ProposalID, Current: r.Current}
		if r.Status == "rejected" {
			res = streamResultJSON{Status: r.Status, ReasonKey: r.ReasonKey}
		}
		if r.Seq > 0 {
			a.streams.notify(sc.ws.ID)
		}
	}
	select {
	case sc.results <- streamResult{ID: req.ClientMutationID, Result: res}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// deferral reports whether the mutation with client_mutation_id id has to
// wait, and for how long. A mutation waits when the connection is over the
// mutation rate limit, or when an earlier mutation was deferred and has not
// been resent yet. Resending the deferred mutation ends the deferral.
func (sc *streamConn) deferral(id string) (time.Duration, bool) {
	now := sc.a.opts.Clock.Now()
	if sc.deferred != "" && sc.deferred != id {
		return sc.deferUntil.Sub(now), true
	}
	sc.deferred = ""
	l := sc.a.limits.mutations
	if l.perMin <= 0 {
		return 0, false
	}
	if ok, _, wait := l.take(sc.ws.ID+"/"+sc.principal().Actor.ID, now); !ok {
		sc.deferred, sc.deferUntil = id, now.Add(wait)
		return wait, true
	}
	return 0, false
}

// retryAfterSeconds rounds a wait up to whole seconds, at least 1.
func retryAfterSeconds(wait time.Duration) int {
	return max(1, int(math.Ceil(wait.Seconds())))
}

// presence validates the user's own presence and forwards it.
func (sc *streamConn) presence(ctx context.Context, m clientMessage, now time.Time) error {
	if !isUUID(m.ItemID) || (m.State != "viewing" && m.State != "editing" && m.State != "idle") || (m.Field != nil && len(*m.Field) > 64) {
		return &closeError{closeProtocolError, "problem.bad_request"}
	}
	// Only presence on an item the sender may see is forwarded.
	p := sc.principal()
	if _, err := sc.ws.DB.GetItem(ctx, p.Viewer(now), m.ItemID); errors.Is(err, store.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	sc.a.streams.presence(sc.ws.ID, sc, presenceJSON{ActorID: p.Actor.ID, ItemID: m.ItemID, State: m.State, Field: m.Field, ExpiresAt: now.Add(presenceTTL).UTC()})
	return nil
}
