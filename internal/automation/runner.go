// Package automation runs workspace automations (specs/automations.md):
// it takes the runs that events queued in the outbox and submits each
// action as an ordinary mutation, for the person the automation runs for,
// through their Automations agent.
package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/google/uuid"

	"github.com/meadowboard/server/internal/domain"
	rules "github.com/meadowboard/server/internal/domain/automation"
	"github.com/meadowboard/server/internal/domain/filter"
	"github.com/meadowboard/server/internal/metrics"
	"github.com/meadowboard/server/internal/mutate"
	"github.com/meadowboard/server/internal/store"
)

// Routes lists the workspaces to run. *store.DB (control plane)
// implements it.
type Routes interface {
	ListMigratableWorkspaces(ctx context.Context) ([]store.WorkspaceRoute, error)
}

// Pools opens workspace databases. *tenancy.Pools implements it.
type Pools interface {
	Get(ctx context.Context, workspaceID, dsnRef string) (*store.DB, error)
}

const (
	lease      = 2 * time.Minute
	batchSize  = 100
	maxBatches = 10 // per workspace and round, so one busy workspace doesn't hold up the others
)

// retryAfter is how long a run waits after an internal error, by the
// attempt that failed. After the last one it is not tried again.
var retryAfter = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute}

// Runner runs the automation runs that are due in every workspace.
type Runner struct {
	Routes Routes
	Pools  Pools
	// Executor returns a workspace's mutation executor: the same one the
	// public API uses, so every action gets the API's checks.
	Executor func(workspaceID string, db *store.DB) (mutate.Executor, error)
	IDs      domain.IDGenerator
	Now      func() time.Time
	Log      *slog.Logger
	Metrics  *Metrics // nil records nothing
	// Jitter returns a value in [-1, 1) that spreads retries; nil means
	// random.
	Jitter func() float64
}

// Run runs due automation runs every interval until ctx is done.
func (r *Runner) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := r.RunOnce(ctx); err != nil && ctx.Err() == nil {
			r.Log.Error("automation runs failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// RunOnce runs the due runs of every workspace, once. A workspace that
// fails is logged, and the others still run.
func (r *Runner) RunOnce(ctx context.Context) error {
	routes, err := r.Routes.ListMigratableWorkspaces(ctx)
	if err != nil {
		return err
	}
	for _, route := range routes {
		db, err := r.Pools.Get(ctx, route.ID, route.DSNRef)
		if err == nil {
			err = r.RunWorkspace(ctx, route.ID, db)
		}
		if err != nil && ctx.Err() == nil {
			r.Log.Error("automation runs failed", "workspace", route.Slug, "error", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// RunWorkspace runs the due runs of one workspace.
func (r *Runner) RunWorkspace(ctx context.Context, workspaceID string, db *store.DB) error {
	ex, err := r.Executor(workspaceID, db)
	if err != nil {
		return err
	}
	for range maxBatches {
		runs, err := db.ClaimAutomationRuns(ctx, r.Now(), lease, batchSize)
		if err != nil {
			return err
		}
		for _, run := range runs {
			started := time.Now()
			res := r.runOne(ctx, &ex, db, run)
			if err := r.finish(ctx, db, run, res); err != nil {
				return err
			}
			r.Metrics.observe(time.Since(started))
		}
		if len(runs) < batchSize {
			return nil
		}
	}
	return nil
}

// outcome is what became of one run.
type outcome int

const (
	completed outcome = iota // every action took effect
	skipped                  // the item is gone, hidden from the agent, or doesn't match
	dropped                  // the automation is gone or disabled
	failed                   // an action was refused, or the run may not act
	retry                    // an internal error; try again later
)

type result struct {
	outcome   outcome
	reasonKey string // for failed
	action    *int   // the failed action, for failed
	err       error  // for retry
}

func failure(reasonKey string, action *int) result {
	return result{outcome: failed, reasonKey: reasonKey, action: action}
}

// runOne runs one automation for one event (specs/automations.md,
// Running).
func (r *Runner) runOne(ctx context.Context, ex *mutate.Executor, db *store.DB, run store.AutomationRun) result {
	internal := func(err error) result { return result{outcome: retry, err: err} }
	a, err := db.GetAutomation(ctx, run.AutomationID)
	if errors.Is(err, store.ErrNotFound) {
		return result{outcome: dropped}
	} else if err != nil {
		return internal(err)
	}
	if !a.Enabled {
		return result{outcome: dropped}
	}
	ev, err := db.GetEvent(ctx, run.EventSeq)
	if err != nil {
		return internal(err)
	}
	if ev.AutomationID != "" {
		// AppendEvent never queues these; only a bug gets here.
		r.Log.Error("automation queued for an automation's event", "seq", ev.Seq)
		return result{outcome: dropped}
	}

	// Who acts: the person's Automations agent, with the person's
	// current role and the agent's scopes.
	person, err := db.GetActor(ctx, a.RunAsActorID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return internal(err)
	}
	if err != nil || person.Kind != "human" || person.Status != "active" {
		return failure("automation.run_as_not_allowed", nil)
	}
	role, err := ex.RoleOf(ctx, person)
	if errors.Is(err, store.ErrNotFound) {
		return failure("automation.run_as_not_allowed", nil)
	} else if err != nil {
		return internal(err)
	}
	if role != "owner" && role != "admin" {
		return failure("automation.run_as_not_allowed", nil)
	}
	agent, err := db.BuiltinAgent(ctx, person.ID, "automations")
	if errors.Is(err, store.ErrNotFound) {
		return failure("automation.agent_disabled", nil)
	} else if err != nil {
		return internal(err)
	}
	if agent.Status != "active" {
		return failure("automation.agent_disabled", nil)
	}
	agentActor, err := db.GetActor(ctx, agent.ActorID)
	if err != nil {
		return internal(err)
	}
	now := r.Now()
	viewer := store.Viewer{ActorID: agent.ActorID, PrincipalID: person.ID, Role: role, Scopes: agent.GrantedScopes, Now: now}

	// Whether it applies: the agent may see the event, the change is the
	// one the trigger names, and the item matches the filter now.
	visible, err := db.EventVisible(ctx, viewer, ev.Seq)
	if err != nil {
		return internal(err)
	}
	if !visible {
		return result{outcome: skipped}
	}
	itemID := ev.Subject.ID
	if ev.Subject.Kind == "comment" {
		itemID = ev.SubjectItemID
	}
	if ev.Subject.Kind != "item" && ev.Subject.Kind != "comment" || itemID == "" {
		return result{outcome: skipped}
	}
	if a.Trigger.Changed != nil {
		var p struct {
			Changes json.RawMessage `json:"changes"`
		}
		if json.Unmarshal(ev.Payload, &p) != nil || !rules.Changed(*a.Trigger.Changed, p.Changes) {
			return result{outcome: skipped}
		}
	}
	node, err := r.filter(ctx, db, a, ev, now)
	if err != nil {
		return internal(err)
	}
	match, err := db.ItemMatchesFilter(ctx, viewer, itemID, a.ProjectID, node)
	if err != nil {
		return internal(err)
	}
	if !match {
		return result{outcome: skipped}
	}

	var actions []rules.Action
	if err := json.Unmarshal(a.Actions, &actions); err != nil {
		return internal(fmt.Errorf("automation %s: actions: %w", a.ID, err))
	}
	eventID, err := uuid.Parse(ev.ID)
	if err != nil {
		return internal(err)
	}
	automationID, err := uuid.Parse(a.ID)
	if err != nil {
		return internal(err)
	}
	caller := mutate.Caller{Actor: agentActor, Viewer: viewer, AutomationID: a.ID}
	for i, act := range actions {
		commentID := rules.DeriveID(rules.PurposeComment, eventID, automationID, i)
		args, err := rules.Substitute(act, itemID, ev.ActorID, commentID.String())
		if err != nil {
			return internal(fmt.Errorf("automation %s: action %d: %w", a.ID, i, err))
		}
		res, err := ex.Submit(ctx, caller, mutate.Request{
			ClientMutationID: rules.DeriveID(rules.PurposeMutation, eventID, automationID, i).String(),
			Name:             act.Name, Version: act.Version, Args: args,
		})
		if err != nil {
			return internal(err)
		}
		switch {
		case res.Status == "applied":
		case res.Status == "rejected" && res.ReasonKey == "item.not_found":
			return result{outcome: skipped}
		case res.Status == "rejected":
			return failure(res.ReasonKey, &i)
		default:
			return failure("automation.action_not_applied", &i)
		}
	}
	return result{outcome: completed}
}

// filter parses the automation's filter for this run: "@me" is the
// triggering actor and "@today" the date in the workspace's time zone.
// No filter matches every item.
func (r *Runner) filter(ctx context.Context, db *store.DB, a store.Automation, ev store.Event, now time.Time) (filter.Node, error) {
	raw := a.Trigger.Filter
	if raw == nil {
		raw = json.RawMessage(`{"all":[]}`)
	}
	loc := time.UTC
	settings, err := db.Settings(ctx)
	if err != nil {
		return filter.Node{}, err
	}
	if l, err := time.LoadLocation(settings.Timezone); err == nil {
		loc = l
	}
	local := now.In(loc)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	return filter.Parse(raw, filter.Moment{Today: today, Now: now, Me: ev.ActorID})
}

// finish records what became of a run (specs/automations.md, Failures).
func (r *Runner) finish(ctx context.Context, db *store.DB, run store.AutomationRun, res result) error {
	now := r.Now()
	if res.outcome == retry {
		if run.Attempts <= len(retryAfter) {
			r.Log.Warn("automation run failed, will retry", "automation", run.AutomationID, "event_seq", run.EventSeq, "attempt", run.Attempts, "error", res.err)
			r.Metrics.count("retried")
			return db.InTx(ctx, func(tx *store.Tx) error {
				return tx.FinishOutboxRow(ctx, run.EventSeq, run.Target, false, now, now.Add(r.spread(retryAfter[run.Attempts-1])))
			})
		}
		r.Log.Warn("automation run gave up", "automation", run.AutomationID, "event_seq", run.EventSeq, "attempt", run.Attempts, "error", res.err)
		res = failure("automation.gave_up", nil)
	}
	var actor, principal string
	if res.outcome == failed {
		var err error
		if actor, principal, err = r.failureActor(ctx, db, run.AutomationID); errors.Is(err, store.ErrNotFound) {
			res = result{outcome: dropped} // deleted meanwhile
		} else if err != nil {
			return err
		}
	}
	err := db.InTx(ctx, func(tx *store.Tx) error {
		pending, err := tx.FinishAutomationRun(ctx, run.EventSeq, run.Target, now)
		if err != nil || !pending {
			return err
		}
		switch res.outcome {
		case completed:
			return tx.RecordAutomationSuccess(ctx, run.AutomationID)
		case failed:
			return r.recordFailure(ctx, tx, run, res, actor, principal, now)
		}
		return nil
	})
	if err != nil {
		return err
	}
	switch res.outcome {
	case completed:
		r.Metrics.count("ran")
	case skipped:
		r.Metrics.count("skipped")
	case dropped:
		r.Metrics.count("dropped")
	case failed:
		r.Log.Warn("automation run failed", "automation", run.AutomationID, "event_seq", run.EventSeq, "attempt", run.Attempts,
			"reason_key", res.reasonKey, "action", res.action)
		r.Metrics.count("failed")
	}
	return nil
}

// failureActor returns who records a failed run: the Automations agent of
// the person the automation runs for, on that person's behalf, or the
// person when they have no agent.
func (r *Runner) failureActor(ctx context.Context, db *store.DB, automationID string) (actor, principal string, err error) {
	a, err := db.GetAutomation(ctx, automationID)
	if err != nil {
		return "", "", err
	}
	agent, err := db.BuiltinAgent(ctx, a.RunAsActorID, "automations")
	if errors.Is(err, store.ErrNotFound) {
		return a.RunAsActorID, a.RunAsActorID, nil
	} else if err != nil {
		return "", "", err
	}
	return agent.ActorID, a.RunAsActorID, nil
}

// recordFailure records a failed run on its automation, and switches the
// automation off at MaxAutomationFailures.
func (r *Runner) recordFailure(ctx context.Context, tx *store.Tx, run store.AutomationRun, res result, actor, principal string, now time.Time) error {
	before, after, switchedOff, err := tx.RecordAutomationFailure(ctx, run.AutomationID, res.reasonKey, res.action, now)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	subject := store.Subject{Kind: "automation", ID: after.ID}
	if after.ProjectID != nil {
		subject.ProjectID = *after.ProjectID
	}
	event := func(eventType string, payload any) error {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		_, err = tx.AppendEvent(ctx, store.NewEvent{ID: r.IDs.NewID().String(), Type: eventType, SchemaVersion: 1,
			ActorID: actor, OnBehalfOfID: principal, Subject: subject, Payload: raw, OccurredAt: now, AutomationID: after.ID})
		return err
	}
	if err := event("automation.failed", map[string]any{"reason_key": res.reasonKey, "action": res.action, "trigger_seq": run.EventSeq}); err != nil {
		return err
	}
	if !switchedOff {
		return nil
	}
	if _, err := tx.BumpConfigVersion(ctx, now); err != nil {
		return err
	}
	r.Log.Info("automation switched off after failing", "automation", after.ID, "failures", after.ConsecutiveFailures)
	return event("automation.updated", map[string]any{
		"changes": map[string]any{
			"enabled":         map[string]any{"from": before.Enabled, "to": after.Enabled},
			"disabled_reason": map[string]any{"from": before.DisabledReason, "to": after.DisabledReason},
		},
		"version": after.Version,
	})
}

// spread moves d by up to 20% either way.
func (r *Runner) spread(d time.Duration) time.Duration {
	j := r.Jitter
	if j == nil {
		j = func() float64 { return rand.Float64()*2 - 1 } //nolint:gosec // jitter, not a secret
	}
	return d + time.Duration(float64(d)*0.2*j())
}

// Metrics are the runner's metrics. A nil *Metrics records nothing. No
// label carries a workspace, automation, item or reason.
type Metrics struct {
	runs    *metrics.CounterVec
	seconds *metrics.HistogramVec
}

// NewMetrics registers the runner's metrics in reg.
func NewMetrics(reg *metrics.Registry) *Metrics {
	m := &Metrics{
		runs: reg.NewCounterVec("meadowboard_automation_runs_total", "Automation runs, by result.", "result"),
		seconds: reg.NewHistogramVec("meadowboard_automation_run_seconds", "Time from claiming an automation run to finishing it.",
			[]float64{0.01, 0.05, 0.1, 0.5, 1, 5, 30}),
	}
	for _, result := range []string{"ran", "skipped", "failed", "retried", "dropped"} {
		m.runs.Add(0, result)
	}
	return m
}

func (m *Metrics) count(result string) {
	if m != nil {
		m.runs.Inc(result)
	}
}

func (m *Metrics) observe(d time.Duration) {
	if m != nil {
		m.seconds.Observe(d.Seconds())
	}
}
