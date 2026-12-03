package api

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

// TestSyncEvents_CursorOlderThanTheReplayWindowIsGone checks that the feed
// replays at most the replay window and answers 410 for older cursors, so
// that the client loads a new snapshot (specs/events.md, Retention).
func TestSyncEvents_CursorOlderThanTheReplayWindowIsGone(t *testing.T) {
	env := newItemsEnv(t)
	env.api.opts.ReplayWindow = 7 * 24 * time.Hour
	var page eventListResponse
	if code := env.getJSON(t, "/v1/sync/events?after=0", env.token, &page); code != http.StatusOK {
		t.Fatalf("fresh cursor: status = %d", code)
	}
	head := page.NextAfter

	env.clock.Advance(6 * 24 * time.Hour)
	env.token = env.issue(t, testHumanID, "", "projects:write", "projects:read", "items:write", "items:read")
	if code := env.getJSON(t, fmt.Sprintf("/v1/sync/events?after=%d", head), env.token, &page); code != http.StatusOK {
		t.Fatalf("six-day-old cursor: status = %d", code)
	}
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "new"}))

	env.clock.Advance(2 * 24 * time.Hour)
	env.token = env.issue(t, testHumanID, "", "projects:read", "items:read")
	// Resuming from 0 would replay events from before the window.
	assertProblem(t, env.get("/v1/sync/events?after=0", "Bearer "+env.token), http.StatusGone, "problem.cursor_too_old")
	// The cursor is eight days old, but every event after it is recent.
	if code := env.getJSON(t, fmt.Sprintf("/v1/sync/events?after=%d", head), env.token, &page); code != http.StatusOK {
		t.Fatalf("cursor followed by recent events: status = %d", code)
	}
	latest := page.NextAfter

	// A workspace that stays quiet for longer than the window can still be
	// followed from its head, which is what a new snapshot returns.
	env.clock.Advance(10 * 24 * time.Hour)
	env.token = env.issue(t, testHumanID, "", "projects:read", "items:read")
	if code := env.getJSON(t, fmt.Sprintf("/v1/sync/events?after=%d", latest), env.token, &page); code != http.StatusOK {
		t.Fatalf("cursor at the head of a quiet log: status = %d", code)
	}
	assertProblem(t, env.get(fmt.Sprintf("/v1/sync/events?after=%d", head), "Bearer "+env.token), http.StatusGone, "problem.cursor_too_old")
}

// TestSubmitMutation_OldMutationIDs checks that a mutation whose UUIDv7 id
// is older than the result retention is rejected, while resending one
// whose result is stored still returns that result.
func TestSubmitMutation_OldMutationIDs(t *testing.T) {
	env := newItemsEnv(t)
	body := func(id, item string) map[string]any {
		return map[string]any{"client_mutation_id": id, "name": "createItem", "version": 1,
			"args": map[string]any{"item_id": item, "project_id": newProject, "title": "x"}}
	}
	first := decodeResult(t, env.mutate(t, env.token, body(mutationID(50), item1)))

	env.clock.Advance(91 * 24 * time.Hour)
	env.token = env.issue(t, testHumanID, "", "projects:read", "items:write", "items:read")
	if again := decodeResult(t, env.mutate(t, env.token, body(mutationID(50), item1))); again.Status != first.Status || again.Seq != first.Seq {
		t.Fatalf("resent result = %+v, want %+v", again, first)
	}
	assertProblem(t, env.mutate(t, env.token, body(mutationID(51), item2)), http.StatusBadRequest, "mutation.too_old")

	// An id created a day ago is accepted.
	day := env.clock.Now().Add(-24 * time.Hour).UnixMilli()
	recent := fmt.Sprintf("%08x-%04x-7000-8000-000000000001", day>>16, day&0xffff)
	decodeResult(t, env.mutate(t, env.token, body(recent, item2)))
}
