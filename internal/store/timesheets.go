package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// TimesheetFilter picks the worklogs a timesheet covers.
type TimesheetFilter struct {
	From, To   time.Time // the first and last day, inclusive
	ProjectIDs []string  // nil for every project
	SpentBy    []string  // whose time; nil for everyone's
}

func (f TimesheetFilter) where(q *visibility) string {
	where := "w.spent_on BETWEEN " + q.arg(f.From) + "::date AND " + q.arg(f.To) + "::date AND " + q.item("i", "p")
	if f.ProjectIDs != nil {
		where += " AND i.project_id = ANY(" + q.arg(f.ProjectIDs) + "::uuid[])"
	}
	if f.SpentBy != nil {
		where += " AND w.spent_by_actor_id = ANY(" + q.arg(f.SpentBy) + "::uuid[])"
	}
	return where
}

const timesheetTables = ` FROM worklogs w JOIN items i ON i.id = w.item_id JOIN projects p ON p.id = i.project_id WHERE `

// TimesheetCell is the time one actor spent on a project on one day.
type TimesheetCell struct {
	SpentByID string
	ProjectID string
	Day       time.Time
	Minutes   int64
}

// Timesheet adds up the time spent per actor, project and day, over the
// items the viewer can see, in that order.
func (db *DB) Timesheet(ctx context.Context, v Viewer, f TimesheetFilter) ([]TimesheetCell, error) {
	q := newVisibility(v)
	where := f.where(q)
	rows, err := db.pool.Query(ctx, `SELECT w.spent_by_actor_id::text, i.project_id::text, w.spent_on, sum(w.minutes)`+timesheetTables+where+`
		GROUP BY w.spent_by_actor_id, i.project_id, w.spent_on ORDER BY w.spent_by_actor_id, i.project_id, w.spent_on`, q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: timesheet: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (TimesheetCell, error) {
		var c TimesheetCell
		err := r.Scan(&c.SpentByID, &c.ProjectID, &c.Day, &c.Minutes)
		return c, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: timesheet: %w", err)
	}
	return out, nil
}

// TimesheetEntry is a worklog with the item it is about.
type TimesheetEntry struct {
	Worklog
	ItemRef   string // such as MDW-12
	ItemTitle string
}

// ListTimesheetEntries returns the worklogs a timesheet covers, the latest
// day first.
func (db *DB) ListTimesheetEntries(ctx context.Context, v Viewer, f TimesheetFilter, after *WorklogCursor, limit int) ([]TimesheetEntry, error) {
	q := newVisibility(v)
	where := f.where(q)
	if after != nil {
		where += " AND (w.spent_on, w.created_at, w.id) < (" + q.arg(after.SpentOn) + "::date, " + q.arg(after.CreatedAt) + ", " + q.arg(after.ID) + "::uuid)"
	}
	rows, err := db.pool.Query(ctx, `SELECT `+worklogColumns+`, p.key || '-' || i.number, i.title`+timesheetTables+where+`
		ORDER BY w.spent_on DESC, w.created_at DESC, w.id DESC LIMIT `+q.arg(limit), q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: timesheet entries: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (TimesheetEntry, error) {
		var e TimesheetEntry
		w := &e.Worklog
		err := r.Scan(&w.ID, &w.ItemID, &w.ProjectID, &w.ActorID, &w.OnBehalfOfID, &w.SpentByID, &w.Minutes, &w.SpentOn, &w.Note, &w.CreatedAt, &e.ItemRef, &e.ItemTitle)
		return e, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: timesheet entries: %w", err)
	}
	return out, nil
}
