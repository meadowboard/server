package api

import (
	"context"
	"sync"
	"time"

	"github.com/meadowboard/server/internal/store"
)

// headPollInterval is how often a workspace's event head is checked while
// sync streams are open. Events written by this process wake streams at
// once; the poll picks up events written by other server processes.
const headPollInterval = 250 * time.Millisecond

// streamHub tracks the open sync streams of every workspace: it wakes them
// when new events are written and forwards presence between them.
type streamHub struct {
	mu         sync.Mutex
	workspaces map[string]*workspaceStreams
	pollEvery  time.Duration
}

// workspaceStreams are the open streams of one workspace.
type workspaceStreams struct {
	db      *store.DB
	conns   map[*streamConn]struct{}
	changed chan struct{} // closed and replaced when the head moves
	head    int64
	stop    context.CancelFunc
}

func newStreamHub() *streamHub {
	return &streamHub{workspaces: map[string]*workspaceStreams{}, pollEvery: headPollInterval}
}

// join registers a stream, and starts watching the workspace's head when
// it is the first.
func (h *streamHub) join(ws Workspace, c *streamConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	w := h.workspaces[ws.ID]
	if w == nil {
		ctx, cancel := context.WithCancel(context.Background())
		w = &workspaceStreams{db: ws.DB, conns: map[*streamConn]struct{}{}, changed: make(chan struct{}), stop: cancel}
		h.workspaces[ws.ID] = w
		go h.poll(ctx, w, h.pollEvery)
	}
	w.conns[c] = struct{}{}
}

// leave unregisters a stream, and stops watching the workspace when it was
// the last one.
func (h *streamHub) leave(wsID string, c *streamConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	w := h.workspaces[wsID]
	if w == nil {
		return
	}
	delete(w.conns, c)
	if len(w.conns) == 0 {
		w.stop()
		delete(h.workspaces, wsID)
	}
}

// changes returns the channel that is closed when the workspace's head
// next moves.
func (h *streamHub) changes(wsID string) <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if w := h.workspaces[wsID]; w != nil {
		return w.changed
	}
	return nil
}

// notify wakes every stream of a workspace, after this process wrote
// events there.
func (h *streamHub) notify(wsID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if w := h.workspaces[wsID]; w != nil {
		close(w.changed)
		w.changed = make(chan struct{})
	}
}

// poll wakes the streams of a workspace whenever its head moves.
func (h *streamHub) poll(ctx context.Context, w *workspaceStreams, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		head, err := w.db.HeadSeq(ctx)
		if err != nil {
			continue // the streams' own reads report database errors
		}
		h.mu.Lock()
		if head != w.head {
			w.head = head
			close(w.changed)
			w.changed = make(chan struct{})
		}
		h.mu.Unlock()
	}
}

// presence forwards a presence message to every other stream of the
// workspace. Each recipient checks that its caller may see the item
// before sending it on.
func (h *streamHub) presence(wsID string, from *streamConn, p presenceJSON) {
	h.mu.Lock()
	defer h.mu.Unlock()
	w := h.workspaces[wsID]
	if w == nil {
		return
	}
	for c := range w.conns {
		if c == from {
			continue
		}
		select {
		case c.presenceIn <- p:
		default: // a slow recipient misses presence, which is refreshed anyway
		}
	}
}
