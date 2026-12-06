package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/meadowboard/server/internal/automation"
	domain "github.com/meadowboard/server/internal/domain/automation"
	"github.com/meadowboard/server/internal/domain/domaintest"
	"github.com/meadowboard/server/internal/metrics"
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
	r := &automation.Runner{Executor: env.api.Executor, IDs: env.api.opts.IDs, Now: env.clock.Now,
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

// eventsOf returns the events an automation's actions caused.
func (e *runnerEnv) eventsOf(t *testing.T, automationID string) []store.Event {
	t.Helper()
	events, err := e.db.EventsAfter(context.Background(), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var out []store.Event
	for _, ev := range events {
		if ev.AutomationID == automationID && ev.Mutation != nil {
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
	if n := env.countEvents(t, "automation.failed"); n != 1 {
		t.Fatalf("failed runs recorded = %d, want only the demoted person's", n)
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

func TestAutomationRuns_FailuresSwitchItOff(t *testing.T) {
	env := newRunnerEnv(t)
	wantApplied(t, env.asSession(t, testHumanID, "admin", "createAutomation", map[string]any{"automation_id": automationB, "name": "Comment on status",
		"trigger": map[string]any{"event": "item.updated", "changed": "status"},
		"actions": []any{map[string]any{"name": "addComment", "version": 1, "args": map[string]any{"item_id": "@item", "body_md": "Seen"}}}}))
	agent, _ := env.db.BuiltinAgent(t.Context(), testHumanID, "automations")
	statuses := []string{env.statuses["todo"], env.statuses["in_progress"]}
	n := 0
	change := func(times int) {
		for range times {
			n++
			wantApplied(t, env.asSession(t, reviewerID, "member", "setStatus", map[string]any{"item_id": item1, "status_id": statuses[n%2]}))
		}
	}
	automation := func() store.Automation {
		a, err := env.db.GetAutomation(t.Context(), automationB)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}

	env.setRole(testHumanAccount, "member")
	change(3)
	env.run(t)
	a := automation()
	if a.ConsecutiveFailures != 3 || a.LastFailure == nil || a.LastFailure.ReasonKey != "automation.run_as_not_allowed" || a.LastFailure.Action != nil || !a.Enabled {
		t.Fatalf("after three failures: %+v", a)
	}
	failed := env.lastEvent(t, "automation.failed")
	trigger := env.lastEvent(t, "item.updated")
	var payload struct {
		ReasonKey  string `json:"reason_key"`
		Action     *int   `json:"action"`
		TriggerSeq int64  `json:"trigger_seq"`
	}
	if err := json.Unmarshal(failed.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.ReasonKey != "automation.run_as_not_allowed" || payload.Action != nil || payload.TriggerSeq != trigger.Seq ||
		failed.ActorID != agent.ActorID || failed.OnBehalfOfID != testHumanID || failed.AutomationID != automationB || failed.Mutation != nil ||
		failed.Subject.Kind != "automation" || failed.Subject.ID != automationB {
		t.Fatalf("automation.failed = %+v %s", failed, failed.Payload)
	}
	if lf, _ := json.Marshal(a.LastFailure); bytes.Contains(failed.Payload, []byte(item1)) || bytes.Contains(lf, []byte(item1)) {
		t.Fatalf("a failure names the item: %s, %s", failed.Payload, lf)
	}

	// A run that completes resets the count.
	env.setRole(testHumanAccount, "admin")
	change(1)
	env.run(t)
	if a := automation(); a.ConsecutiveFailures != 0 || len(env.eventsOf(t, automationB)) != 1 {
		t.Fatalf("after a success: %d failures, %d actions", a.ConsecutiveFailures, len(env.eventsOf(t, automationB)))
	}

	// Ten failures in a row switch it off.
	env.setRole(testHumanAccount, "member")
	configBefore, _ := env.db.ConfigVersion(t.Context())
	change(10)
	env.run(t)
	a = automation()
	if a.Enabled || a.DisabledReason == nil || *a.DisabledReason != "failing" || a.ConsecutiveFailures != 10 {
		t.Fatalf("after ten failures: %+v", a)
	}
	if v, _ := env.db.ConfigVersion(t.Context()); v != configBefore+1 {
		t.Fatalf("config_version = %d, want %d", v, configBefore+1)
	}
	off := env.lastEvent(t, "automation.updated")
	var changes struct {
		Changes map[string]struct{ From, To any } `json:"changes"`
		Version int64                             `json:"version"`
	}
	_ = json.Unmarshal(off.Payload, &changes)
	if changes.Changes["enabled"].To != false || changes.Changes["disabled_reason"].To != "failing" || changes.Version != a.Version ||
		off.Mutation != nil || off.AutomationID != automationB {
		t.Fatalf("automation.updated = %+v %s", off, off.Payload)
	}
	if n := env.countEvents(t, "automation.failed"); n != 13 {
		t.Fatalf("automation.failed events = %d, want 13", n)
	}

	// Switched back on by an admin, it runs as them.
	wantApplied(t, env.asSession(t, reviewerID, "admin", "updateAutomation", map[string]any{"automation_id": automationB, "fields": map[string]any{"enabled": true}}))
	if a := automation(); !a.Enabled || a.DisabledReason != nil || a.ConsecutiveFailures != 0 || a.RunAsActorID != reviewerID {
		t.Fatalf("switched back on: %+v", a)
	}
}

func TestAutomationRuns_InternalErrorsAreRetriedThenGivenUp(t *testing.T) {
	env := newRunnerEnv(t)
	reg := metrics.NewRegistry()
	env.runner.Metrics = automation.NewMetrics(reg)
	attempts := 0
	executor := env.runner.Executor
	env.runner.Executor = func(id string, db *store.DB) (mutate.Executor, error) {
		ex, err := executor(id, db)
		handlers := map[string]mutate.Handler{}
		for k, v := range ex.Handlers {
			handlers[k] = v
		}
		handlers["addComment"] = func(context.Context, *mutate.Mutation) error {
			attempts++
			return errors.New("the database went away")
		}
		ex.Handlers = handlers
		return ex, err
	}
	wantApplied(t, env.asSession(t, testHumanID, "admin", "createAutomation", map[string]any{"automation_id": automationB, "name": "Comment on status",
		"trigger": map[string]any{"event": "item.updated", "changed": "status"},
		"actions": []any{map[string]any{"name": "addComment", "version": 1, "args": map[string]any{"item_id": "@item", "body_md": "Seen"}}}}))
	wantApplied(t, env.asSession(t, reviewerID, "member", "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}))

	runOnce := func() {
		t.Helper()
		if err := env.runner.RunWorkspace(t.Context(), testWorkspaceID, env.db); err != nil {
			t.Fatal(err)
		}
	}
	runOnce()
	for i, wait := range []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute} {
		if attempts != i+1 || env.countEvents(t, "automation.failed") != 0 {
			t.Fatalf("attempt %d: %d attempts, %d failures", i+1, attempts, env.countEvents(t, "automation.failed"))
		}
		env.clock.Advance(wait - time.Second)
		runOnce()
		if attempts != i+1 {
			t.Fatalf("retried %d before its time", i+1)
		}
		env.clock.Advance(time.Second)
		runOnce()
	}
	if attempts != 5 {
		t.Fatalf("attempts = %d, want 5", attempts)
	}
	failed := env.lastEvent(t, "automation.failed")
	var payload struct {
		ReasonKey string `json:"reason_key"`
	}
	if json.Unmarshal(failed.Payload, &payload) != nil || payload.ReasonKey != "automation.gave_up" {
		t.Fatalf("automation.failed = %s", failed.Payload)
	}
	if left := env.pendingRuns(t); len(left) != 0 {
		t.Fatalf("runs left: %v", left)
	}
	var text bytes.Buffer
	if err := reg.WriteText(&text); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{`meadowboard_automation_runs_total{result="retried"} 4`, `meadowboard_automation_runs_total{result="failed"} 1`,
		`meadowboard_automation_runs_total{result="ran"} 0`, `meadowboard_automation_run_seconds_count 5`} {
		if !bytes.Contains(text.Bytes(), []byte(line+"\n")) {
			t.Errorf("metrics lack %s:\n%s", line, text.String())
		}
	}
}
