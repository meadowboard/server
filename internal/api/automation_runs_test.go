package api

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/meadowboard/server/internal/automation"
	domain "github.com/meadowboard/server/internal/domain/automation"
	"github.com/meadowboard/server/internal/domain/domaintest"
	"github.com/meadowboard/server/internal/mutate"
	"github.com/meadowboard/server/internal/store"
)

// clockIDs makes UUIDv7s at the test clock's time, so the ids an
// automation run derives from an event are recent enough to submit.
type clockIDs struct {
	clock *domaintest.FixedClock
	mu    sync.Mutex
	n     uint64
}

func (c *clockIDs) NewID() uuid.UUID {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
	var id uuid.UUID
	var ms [8]byte
	binary.BigEndian.PutUint64(ms[:], uint64(c.clock.Now().UnixMilli()))
	copy(id[:6], ms[2:]) // the 48-bit millisecond timestamp
	binary.BigEndian.PutUint64(id[8:], c.n)
	id[6] = 0x70
	id[8] = 0x80 | id[8]&0x3f
	return id
}

type runnerEnv struct {
	*proposalsEnv
	runner *automation.Runner
}

func newRunnerEnv(t *testing.T) *runnerEnv {
	t.Helper()
	env := newProposalsEnv(t)
	env.api.opts.IDs = &clockIDs{clock: env.clock}
	env.setRole(testHumanAccount, "admin")
	r := &automation.Runner{Executor: env.api.Executor, Now: env.clock.Now,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Jitter: func() float64 { return 0 }}
	return &runnerEnv{proposalsEnv: env, runner: r}
}

func (e *runnerEnv) run(t *testing.T) {
	t.Helper()
	if err := e.runner.RunWorkspace(context.Background(), testWorkspaceID, e.db); err != nil {
		t.Fatal(err)
	}
	if left := e.pendingRuns(t); len(left) != 0 {
		t.Fatalf("runs left: %v", left)
	}
}

// eventsOf returns the events an automation caused.
func (e *runnerEnv) eventsOf(t *testing.T, automationID string) []store.Event {
	t.Helper()
	events, err := e.db.EventsAfter(context.Background(), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var out []store.Event
	for _, ev := range events {
		if ev.AutomationID == automationID {
			out = append(out, ev)
		}
	}
	return out
}

func TestAutomationRuns_ACommentRunsTheActions(t *testing.T) {
	env := newRunnerEnv(t)
	wantApplied(t, env.asSession(t, testHumanID, "admin", "createAutomation", env.automationArgs(automationA)))
	agent, err := env.db.BuiltinAgent(t.Context(), testHumanID, "automations")
	if err != nil {
		t.Fatal(err)
	}

	wantApplied(t, env.asSession(t, reviewerID, "member", "addComment", map[string]any{"comment_id": "0193a5e0-0000-7000-8000-00000000a7e1", "item_id": item1, "body_md": "Any news?"}))
	env.run(t)

	it := env.item(t, item1).Item
	if it.StatusID != env.statuses["done"] || it.AssigneeActorID == nil || *it.AssigneeActorID != reviewerID {
		t.Fatalf("item after the run: status %s, assignee %v", it.StatusID, it.AssigneeActorID)
	}
	events := env.eventsOf(t, automationA)
	if len(events) == 0 {
		t.Fatal("the run recorded no events")
	}
	for _, ev := range events {
		if ev.ActorID != agent.ActorID || ev.OnBehalfOfID != testHumanID || ev.Mutation == nil {
			t.Fatalf("%s by %s for %s, mutation %v", ev.Type, ev.ActorID, ev.OnBehalfOfID, ev.Mutation)
		}
	}

	// The assignee's own comment doesn't match the filter, and the run's
	// own events queued nothing.
	wantApplied(t, env.asSession(t, reviewerID, "member", "addComment", map[string]any{"comment_id": "0193a5e0-0000-7000-8000-00000000a7e2", "item_id": item1, "body_md": "Thanks"}))
	before := len(env.eventsOf(t, automationA))
	env.run(t)
	if after := len(env.eventsOf(t, automationA)); after != before {
		t.Fatalf("the assignee's comment ran the automation: %d events, want %d", after, before)
	}
}

func TestAutomationRuns_EachActionTakesEffectOnce(t *testing.T) {
	env := newRunnerEnv(t)
	wantApplied(t, env.asSession(t, testHumanID, "admin", "createAutomation", map[string]any{"automation_id": automationB, "project_id": newProject, "name": "Note changes",
		"trigger": map[string]any{"event": "item.updated", "changed": "status"},
		"actions": []any{
			map[string]any{"name": "addComment", "version": 1, "args": map[string]any{"item_id": "@item", "body_md": "Status changed"}},
			map[string]any{"name": "addLabel", "version": 1, "args": map[string]any{"item_id": "@item", "label_id": env.label(t)}},
		}}))
	wantApplied(t, env.asSession(t, reviewerID, "member", "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["in_progress"]}))

	// A run that stopped after its first action: the action was applied
	// with its derived ids before the row was finished.
	ev := env.lastEvent(t, "item.updated")
	agent, _ := env.db.BuiltinAgent(t.Context(), testHumanID, "automations")
	agentActor, _ := env.db.GetActor(t.Context(), agent.ActorID)
	ex, _ := env.api.Executor(testWorkspaceID, env.db)
	eventID, automationID := uuid.MustParse(ev.ID), uuid.MustParse(automationB)
	args, _ := json.Marshal(map[string]any{"item_id": item1, "body_md": "Status changed", "comment_id": domain.DeriveID(domain.PurposeComment, eventID, automationID, 0)})
	res, err := ex.Submit(t.Context(), callerFor(agentActor, testHumanID, "admin", agent.GrantedScopes, env.clock.Now(), automationB),
		mutationRequest(domain.DeriveID(domain.PurposeMutation, eventID, automationID, 0).String(), "addComment", args))
	if err != nil || res.Status != "applied" {
		t.Fatalf("first action = %+v, %v", res, err)
	}

	env.run(t)
	if n := env.countEvents(t, "comment.created"); n != 1 {
		t.Fatalf("comments = %d, want 1", n)
	}
	if labels := env.item(t, item1).Item.LabelIDs; len(labels) != 1 {
		t.Fatalf("labels = %v, want the automation's", labels)
	}
	// The status change that triggered it was not the automation's, but
	// its own comment and label are, and they triggered nothing.
	if n := len(env.eventsOf(t, automationB)); n != 2 {
		t.Fatalf("automation events = %d, want 2", n)
	}
}

func TestAutomationRuns_SkippedAndFailed(t *testing.T) {
	env := newRunnerEnv(t)
	wantApplied(t, env.asSession(t, testHumanID, "admin", "createAutomation", map[string]any{"automation_id": automationB, "name": "Comment on priority",
		"trigger": map[string]any{"event": "item.updated", "changed": "status"},
		"actions": []any{map[string]any{"name": "addComment", "version": 1, "args": map[string]any{"item_id": "@item", "body_md": "Seen"}}}}))

	// Another change than the one the trigger names.
	wantApplied(t, env.asSession(t, testHumanID, "admin", "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"title": "Renamed"}}))
	env.run(t)
	// A confidential item: the agent may not see it.
	wantApplied(t, env.asSession(t, testHumanID, "admin", "setConfidential", map[string]any{"item_id": item1, "confidential": true, "embargo_until": nil}))
	wantApplied(t, env.asSession(t, testHumanID, "admin", "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}))
	env.run(t)
	wantApplied(t, env.asSession(t, testHumanID, "admin", "setConfidential", map[string]any{"item_id": item1, "confidential": false, "embargo_until": nil}))
	// The person it runs for is no longer an admin.
	env.setRole(testHumanAccount, "member")
	wantApplied(t, env.asSession(t, reviewerID, "member", "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["todo"]}))
	env.run(t)
	if n := len(env.eventsOf(t, automationB)); n != 0 {
		t.Fatalf("the automation acted %d times", n)
	}

	// Back as an admin, it runs.
	env.setRole(testHumanAccount, "admin")
	wantApplied(t, env.asSession(t, reviewerID, "member", "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["in_progress"]}))
	env.run(t)
	if n := len(env.eventsOf(t, automationB)); n != 1 {
		t.Fatalf("the automation acted %d times, want 1", n)
	}
}

// label creates a label in the test project.
func (e *runnerEnv) label(t *testing.T) string {
	t.Helper()
	wantApplied(t, e.asSession(t, testHumanID, "admin", "createLabel", map[string]any{"label_id": autoLabel, "project_id": newProject, "name": "Noted", "color": "red"}))
	return autoLabel
}

func callerFor(agent store.Actor, principal, role string, scopes []string, now time.Time, automationID string) mutate.Caller {
	return mutate.Caller{Actor: agent, Viewer: store.Viewer{ActorID: agent.ID, PrincipalID: principal, Role: role, Scopes: scopes, Now: now}, AutomationID: automationID}
}

func mutationRequest(id, name string, args json.RawMessage) mutate.Request {
	return mutate.Request{ClientMutationID: id, Name: name, Version: 1, Args: args}
}
