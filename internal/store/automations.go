package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/meadowboard/server/internal/domain/filter"
)

// AutomationTrigger is what starts an automation (specs/automations.md).
type AutomationTrigger struct {
	Event   string          `json:"event"`
	Changed *string         `json:"changed,omitempty"`
	Filter  json.RawMessage `json:"filter,omitempty"` // nil matches every item
}

// AutomationFailure is the last failed run of an automation.
type AutomationFailure struct {
	At        time.Time `json:"at"`
	ReasonKey string    `json:"reason_key"`
	Action    *int      `json:"action"`
}

// Automation is a rule that runs item mutations when items change.
type Automation struct {
	ID                  string
	ProjectID           *string // nil for every project
	Name                string
	Enabled             bool
	Trigger             AutomationTrigger
	Actions             json.RawMessage // [{name, version, args}]
	RunAsActorID        string
	DisabledReason      *string
	ConsecutiveFailures int
	LastFailure         *AutomationFailure
	Version             int64
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

const automationColumns = `a.id::text, a.project_id::text, a.name, a.enabled, a.trigger_event, a.trigger_changed, a.trigger_filter,
	a.actions, a.run_as_actor_id::text, a.disabled_reason, a.consecutive_failures, a.last_failure_at, a.last_failure_reason,
	a.last_failure_action, a.version, a.created_at, a.updated_at`

func scanAutomation(r pgx.Row) (Automation, error) {
	var a Automation
	var filter, actions []byte
	var failedAt *time.Time
	var failReason *string
	var failAction *int
	if err := r.Scan(&a.ID, &a.ProjectID, &a.Name, &a.Enabled, &a.Trigger.Event, &a.Trigger.Changed, &filter, &actions,
		&a.RunAsActorID, &a.DisabledReason, &a.ConsecutiveFailures, &failedAt, &failReason, &failAction, &a.Version,
		&a.CreatedAt, &a.UpdatedAt); err != nil {
		return Automation{}, err
	}
	if filter != nil {
		a.Trigger.Filter = filter
	}
	a.Actions = actions
	if failedAt != nil && failReason != nil {
		a.LastFailure = &AutomationFailure{At: *failedAt, ReasonKey: *failReason, Action: failAction}
	}
	return a, nil
}

// ListAutomations returns the workspace-wide automations and those of the
// projects the viewer can see, disabled ones included, workspace-wide
// first, then by project and id.
func (db *DB) ListAutomations(ctx context.Context, v Viewer) ([]Automation, error) {
	q := newVisibility(v)
	rows, err := db.pool.Query(ctx, `SELECT `+automationColumns+` FROM automations a LEFT JOIN projects p ON p.id = a.project_id
		WHERE a.project_id IS NULL OR `+q.project("p")+`
		ORDER BY a.project_id NULLS FIRST, a.id`, q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list automations: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Automation, error) { return scanAutomation(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list automations: %w", err)
	}
	return out, nil
}

// LockAutomation locks an automation the viewer can see, or returns
// ErrNotFound.
func (tx *Tx) LockAutomation(ctx context.Context, v Viewer, id string) (Automation, error) {
	q := newVisibility(v)
	a, err := scanAutomation(tx.tx.QueryRow(ctx, `SELECT `+automationColumns+` FROM automations a LEFT JOIN projects p ON p.id = a.project_id
		WHERE a.id = `+q.arg(id)+` AND (a.project_id IS NULL OR `+q.project("p")+`) FOR UPDATE OF a`, q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Automation{}, ErrNotFound
	}
	if err != nil {
		return Automation{}, fmt.Errorf("store: lock automation: %w", err)
	}
	return a, nil
}

// CountAutomations returns how many automations a scope has, disabled
// ones included.
func (tx *Tx) CountAutomations(ctx context.Context, projectID *string) (int, error) {
	var n int
	err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM automations WHERE project_id IS NOT DISTINCT FROM $1::uuid`, projectID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: count automations: %w", err)
	}
	return n, nil
}

// InsertAutomation adds an automation and returns it as stored.
func (tx *Tx) InsertAutomation(ctx context.Context, a Automation, at time.Time) (Automation, error) {
	a, err := scanAutomation(tx.tx.QueryRow(ctx, `INSERT INTO automations AS a (id, project_id, name, enabled, trigger_event, trigger_changed,
			trigger_filter, actions, run_as_actor_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $10)
		RETURNING `+automationColumns, a.ID, a.ProjectID, a.Name, a.Enabled, a.Trigger.Event, a.Trigger.Changed,
		nullJSON(a.Trigger.Filter), []byte(a.Actions), a.RunAsActorID, at))
	if err != nil {
		return Automation{}, fmt.Errorf("store: insert automation: %w", err)
	}
	return a, nil
}

// UpdateAutomation stores an automation's name, enabled, trigger, actions,
// run_as_actor_id and disabled_reason, resets its failure count when it
// is enabled, and returns it as stored.
func (tx *Tx) UpdateAutomation(ctx context.Context, a Automation, at time.Time) (Automation, error) {
	a, err := scanAutomation(tx.tx.QueryRow(ctx, `UPDATE automations AS a SET name = $2, enabled = $3, trigger_event = $4, trigger_changed = $5,
			trigger_filter = $6, actions = $7, run_as_actor_id = $8, disabled_reason = $9,
			consecutive_failures = CASE WHEN $3 AND NOT a.enabled THEN 0 ELSE a.consecutive_failures END,
			version = a.version + 1, updated_at = $10
		WHERE a.id = $1 RETURNING `+automationColumns, a.ID, a.Name, a.Enabled, a.Trigger.Event, a.Trigger.Changed,
		nullJSON(a.Trigger.Filter), []byte(a.Actions), a.RunAsActorID, a.DisabledReason, at))
	if errors.Is(err, pgx.ErrNoRows) {
		return Automation{}, ErrNotFound
	}
	if err != nil {
		return Automation{}, fmt.Errorf("store: update automation: %w", err)
	}
	if err := tx.dropAutomationRuns(ctx, a.ID); err != nil {
		return Automation{}, err
	}
	return a, nil
}

// DeleteAutomation deletes an automation and its pending runs.
func (tx *Tx) DeleteAutomation(ctx context.Context, id string) error {
	tag, err := tx.tx.Exec(ctx, `DELETE FROM automations WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("store: delete automation: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return tx.dropAutomationRuns(ctx, id)
}

// dropAutomationRuns deletes an automation's runs that have not finished,
// so that a run never resumes with a changed definition or for another
// person (specs/automations.md, Running).
func (tx *Tx) dropAutomationRuns(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM outbox WHERE target = $1 AND delivered_at IS NULL`, AutomationTargetPrefix+id); err != nil {
		return fmt.Errorf("store: drop automation runs: %w", err)
	}
	return nil
}

// AutomationTargetPrefix starts the outbox target of an automation's run:
// "automation:<automation id>".
const AutomationTargetPrefix = "automation:"

// AutomationRun is a pending run of one automation for one event.
type AutomationRun struct {
	EventSeq     int64
	Target       string
	AutomationID string
	Attempts     int // including this one
}

// ClaimAutomationRuns returns up to limit automation runs that are due,
// in event order and, for one event, in the order the automations were
// created, and leases them until now+lease so that another server
// instance doesn't run them too. A claimed run counts as an attempt.
func (db *DB) ClaimAutomationRuns(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]AutomationRun, error) {
	rows, err := db.pool.Query(ctx, `WITH due AS (
			SELECT event_seq, target FROM outbox
			WHERE delivered_at IS NULL AND target LIKE '`+AutomationTargetPrefix+`%' AND (next_attempt_at IS NULL OR next_attempt_at <= $1)
			ORDER BY event_seq, target
			LIMIT $3 FOR UPDATE SKIP LOCKED
		)
		UPDATE outbox o SET attempts = o.attempts + 1, next_attempt_at = $2
		FROM due WHERE o.event_seq = due.event_seq AND o.target = due.target
		RETURNING o.event_seq, o.target, o.attempts`, now, now.Add(lease), limit)
	if err != nil {
		return nil, fmt.Errorf("store: claim automation runs: %w", err)
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (AutomationRun, error) {
		var run AutomationRun
		err := r.Scan(&run.EventSeq, &run.Target, &run.Attempts)
		run.AutomationID = strings.TrimPrefix(run.Target, AutomationTargetPrefix)
		return run, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: claim automation runs: %w", err)
	}
	// Automation ids are UUIDv7, so their text sorts in creation order.
	slices.SortFunc(list, func(a, b AutomationRun) int {
		return cmp.Or(cmp.Compare(a.EventSeq, b.EventSeq), cmp.Compare(a.Target, b.Target))
	})
	return list, nil
}

// ProjectOf returns the project of a status, label, cycle or release,
// or ErrNotFound. table is one of statuses, labels, cycles or releases.
func (tx *Tx) ProjectOf(ctx context.Context, table, id string) (string, error) {
	switch table {
	case "statuses", "labels", "cycles", "releases":
	default:
		return "", fmt.Errorf("store: project of: unknown table %q", table)
	}
	var projectID string
	err := tx.tx.QueryRow(ctx, `SELECT project_id::text FROM `+table+` WHERE id = $1`, id).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("store: project of: %w", err)
	}
	return projectID, nil
}

// FieldInScope returns the field with key that a scope may use: for a
// project (projectID set) the workspace-wide one or the project's own,
// for the workspace-wide scope only a workspace-wide one. Archived fields
// are returned too.
func (tx *Tx) FieldInScope(ctx context.Context, projectID *string, key string) (Field, error) {
	f, err := scanField(tx.tx.QueryRow(ctx, `SELECT `+fieldColumns+` FROM fields f
		WHERE f.key = $2 AND (f.project_id IS NULL OR f.project_id = $1::uuid)`, projectID, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return Field{}, ErrNotFound
	}
	if err != nil {
		return Field{}, fmt.Errorf("store: field in scope: %w", err)
	}
	return f, nil
}

// GetAutomation returns an automation for the server's automation runner,
// whatever anyone may see, or ErrNotFound.
func (db *DB) GetAutomation(ctx context.Context, id string) (Automation, error) {
	a, err := scanAutomation(db.pool.QueryRow(ctx, `SELECT `+automationColumns+` FROM automations a WHERE a.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Automation{}, ErrNotFound
	}
	if err != nil {
		return Automation{}, fmt.Errorf("store: get automation: %w", err)
	}
	return a, nil
}

// ItemMatchesFilter reports whether the viewer can see an item that
// matches a parsed filter, in a project that is not archived and, when
// projectID is set, in that project (specs/automations.md, Trigger).
func (db *DB) ItemMatchesFilter(ctx context.Context, v Viewer, itemID string, projectID *string, f filter.Node) (bool, error) {
	q := newVisibility(v)
	where := []string{"i.id = " + q.arg(itemID) + "::uuid", q.item("i", "p"), "p.archived_at IS NULL", compile(q, f)}
	if projectID != nil {
		where = append(where, "i.project_id = "+q.arg(*projectID)+"::uuid")
	}
	var ok bool
	err := db.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM items i JOIN projects p ON p.id = i.project_id WHERE `+
		strings.Join(where, " AND ")+`)`, q.args...).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("store: item matches filter: %w", err)
	}
	return ok, nil
}

// FinishAutomationRun marks a claimed run finished, and reports whether
// it was still pending, so that a run two servers took is recorded once.
func (tx *Tx) FinishAutomationRun(ctx context.Context, seq int64, target string, at time.Time) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `UPDATE outbox SET delivered_at = $3, next_attempt_at = NULL
		WHERE event_seq = $1 AND target = $2 AND delivered_at IS NULL`, seq, target, at)
	if err != nil {
		return false, fmt.Errorf("store: finish automation run: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// MaxAutomationFailures is how many consecutive failed runs switch an
// automation off (specs/automations.md, Failures).
const MaxAutomationFailures = 10

// RecordAutomationFailure records a failed run on an automation:
// last_failure and one more consecutive failure. When that makes
// MaxAutomationFailures and the automation is enabled, it is switched
// off with disabled_reason "failing" and a new version, and switchedOff
// is true; before is then the automation as it was. It returns
// ErrNotFound when the automation is gone.
func (tx *Tx) RecordAutomationFailure(ctx context.Context, id, reasonKey string, action *int, at time.Time) (before, after Automation, switchedOff bool, err error) {
	before, err = scanAutomation(tx.tx.QueryRow(ctx, `SELECT `+automationColumns+` FROM automations a WHERE a.id = $1 FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Automation{}, Automation{}, false, ErrNotFound
	}
	if err != nil {
		return Automation{}, Automation{}, false, fmt.Errorf("store: record automation failure: %w", err)
	}
	switchedOff = before.Enabled && before.ConsecutiveFailures+1 >= MaxAutomationFailures
	after, err = scanAutomation(tx.tx.QueryRow(ctx, `UPDATE automations a SET consecutive_failures = a.consecutive_failures + 1,
			last_failure_at = $2, last_failure_reason = $3, last_failure_action = $4,
			enabled = CASE WHEN $5 THEN false ELSE a.enabled END,
			disabled_reason = CASE WHEN $5 THEN 'failing' ELSE a.disabled_reason END,
			version = CASE WHEN $5 THEN a.version + 1 ELSE a.version END,
			updated_at = CASE WHEN $5 THEN $2 ELSE a.updated_at END
		WHERE a.id = $1 RETURNING `+automationColumns, id, at, reasonKey, action, switchedOff))
	if err != nil {
		return Automation{}, Automation{}, false, fmt.Errorf("store: record automation failure: %w", err)
	}
	return before, after, switchedOff, nil
}

// RecordAutomationSuccess resets an automation's count of consecutive
// failures after a run that completed. It writes nothing when the count
// is already zero.
func (tx *Tx) RecordAutomationSuccess(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE automations SET consecutive_failures = 0 WHERE id = $1 AND consecutive_failures <> 0`, id); err != nil {
		return fmt.Errorf("store: record automation success: %w", err)
	}
	return nil
}
