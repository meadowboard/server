package api

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// maxTimesheetDays is the longest period a timesheet covers
// (specs/time-tracking.md).
const maxTimesheetDays = 366

// maxTimesheetIDs is the most projects or people a timesheet is narrowed to.
const maxTimesheetIDs = 100

type timesheetDayJSON struct {
	Date    string `json:"date"`
	Minutes int64  `json:"minutes"`
}

type timesheetRowJSON struct {
	SpentByActorID string             `json:"spent_by_actor_id"`
	ProjectID      string             `json:"project_id"`
	TotalMinutes   int64              `json:"total_minutes"`
	Days           []timesheetDayJSON `json:"days"`
}

type timesheetJSON struct {
	From         string             `json:"from"`
	To           string             `json:"to"`
	TotalMinutes int64              `json:"total_minutes"`
	Rows         []timesheetRowJSON `json:"rows"`
}

type timesheetEntryJSON struct {
	Worklog   wire.Worklog `json:"worklog"`
	ProjectID string       `json:"project_id"`
	ItemRef   string       `json:"item_ref"`
	ItemTitle string       `json:"item_title"`
}

type timesheetEntryListJSON struct {
	Entries    []timesheetEntryJSON `json:"entries"`
	NextCursor *string              `json:"next_cursor"`
}

// timesheetFilter reads the query parameters both timesheet operations take.
func timesheetFilter(q url.Values) (store.TimesheetFilter, bool) {
	var f store.TimesheetFilter
	var err error
	if f.From, err = time.Parse(time.DateOnly, q.Get("from")); err != nil {
		return f, false
	}
	if f.To, err = time.Parse(time.DateOnly, q.Get("to")); err != nil {
		return f, false
	}
	if f.To.Before(f.From) || !f.To.Before(f.From.AddDate(0, 0, maxTimesheetDays)) {
		return f, false
	}
	var ok bool
	if f.ProjectIDs, ok = uuidList(q, "project_id"); !ok {
		return f, false
	}
	f.SpentBy, ok = uuidList(q, "spent_by")
	return f, ok
}

// uuidList reads a comma-separated query parameter of ids, nil when it is
// absent.
func uuidList(q url.Values, name string) ([]string, bool) {
	values, given := q[name]
	if !given {
		return nil, true
	}
	ids := []string{}
	for _, v := range values {
		for id := range strings.SplitSeq(v, ",") {
			if !isUUID(id) || len(ids) == maxTimesheetIDs {
				return nil, false
			}
			ids = append(ids, id)
		}
	}
	return ids, true
}

// getTimesheet is GET /v1/timesheet: the time spent per person, project
// and day, over the items the caller can see.
func (a *API) getTimesheet(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "items:read")
	if !ok {
		return
	}
	f, ok := timesheetFilter(r.URL.Query())
	if !ok {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	cells, err := ws.DB.Timesheet(r.Context(), p.Viewer(a.opts.Clock.Now()), f)
	if err != nil {
		a.internalError(w, r, "timesheet", err)
		return
	}
	out := timesheetJSON{From: f.From.Format(time.DateOnly), To: f.To.Format(time.DateOnly), Rows: []timesheetRowJSON{}}
	for _, c := range cells {
		n := len(out.Rows)
		if n == 0 || out.Rows[n-1].SpentByActorID != c.SpentByID || out.Rows[n-1].ProjectID != c.ProjectID {
			out.Rows = append(out.Rows, timesheetRowJSON{SpentByActorID: c.SpentByID, ProjectID: c.ProjectID})
			n++
		}
		row := &out.Rows[n-1]
		row.Days = append(row.Days, timesheetDayJSON{Date: c.Day.Format(time.DateOnly), Minutes: c.Minutes})
		row.TotalMinutes += c.Minutes
		out.TotalMinutes += c.Minutes
	}
	writeJSON(w, http.StatusOK, out)
}

// listTimesheetEntries is GET /v1/timesheet/entries: the worklogs a
// timesheet adds up, the latest day first.
func (a *API) listTimesheetEntries(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "items:read")
	if !ok {
		return
	}
	cursor, limit, err := worklogPaging(r)
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	f, ok := timesheetFilter(r.URL.Query())
	if !ok {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	entries, err := ws.DB.ListTimesheetEntries(r.Context(), p.Viewer(a.opts.Clock.Now()), f, cursor, limit+1)
	if err != nil {
		a.internalError(w, r, "timesheet entries", err)
		return
	}
	out := timesheetEntryListJSON{Entries: []timesheetEntryJSON{}}
	if len(entries) > limit {
		entries = entries[:limit]
		out.NextCursor = nextWorklogCursor(r, entries[limit-1].Worklog)
	}
	for _, e := range entries {
		out.Entries = append(out.Entries, timesheetEntryJSON{Worklog: wire.FromWorklog(e.Worklog), ProjectID: e.ProjectID, ItemRef: e.ItemRef, ItemTitle: e.ItemTitle})
	}
	writeJSON(w, http.StatusOK, out)
}
