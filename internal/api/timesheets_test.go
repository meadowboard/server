package api

import (
	"maps"
	"net/http"
	"slices"
	"testing"
)

const timesheetWeek = "?from=2027-01-04&to=2027-01-10"

// timesheet returns the minutes per "actor project date" and the total.
func (e *itemsEnv) timesheet(t *testing.T, token, query string) (map[string]int64, int64) {
	t.Helper()
	var out timesheetJSON
	if code := e.getJSON(t, "/v1/timesheet"+query, token, &out); code != http.StatusOK {
		t.Fatalf("timesheet%s = %d", query, code)
	}
	cells := map[string]int64{}
	var total int64
	for _, row := range out.Rows {
		var sum int64
		for _, d := range row.Days {
			cells[row.SpentByActorID+" "+row.ProjectID+" "+d.Date] = d.Minutes
			sum += d.Minutes
		}
		if sum != row.TotalMinutes {
			t.Errorf("row %+v adds up to %d", row, sum)
		}
		total += sum
	}
	if total != out.TotalMinutes {
		t.Errorf("total = %d, rows add up to %d", out.TotalMinutes, total)
	}
	return cells, total
}

func (e *itemsEnv) timesheetEntries(t *testing.T, token, query string) ([]timesheetEntryJSON, *string) {
	t.Helper()
	var out timesheetEntryListJSON
	if code := e.getJSON(t, "/v1/timesheet/entries"+query, token, &out); code != http.StatusOK {
		t.Fatalf("timesheet entries%s = %d", query, code)
	}
	return out.Entries, out.NextCursor
}

const timesheetProject = "0193a5e0-0000-7000-8000-00000000fd01"

// newTimesheetEnv logs time of two people and an agent in two projects.
func newTimesheetEnv(t *testing.T) *proposalsEnv {
	t.Helper()
	env := newProposalsEnv(t)
	decodeResult(t, env.send(t, "createProject", map[string]any{"project_id": timesheetProject, "key": "OTH", "name": "Other"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": timesheetProject, "title": "Elsewhere"}))
	log := func(token, id, item string, minutes int, day, spentBy string) {
		t.Helper()
		if res := decodeResult(t, env.sendAs(t, token, "logWork", map[string]any{"worklog_id": id, "item_id": item, "minutes": minutes, "spent_on": day, "spent_by": spentBy})); res.Status != "applied" {
			t.Fatalf("logWork = %+v", res)
		}
	}
	log(env.token, worklog1, item1, 60, "2027-01-04", "actor")
	log(env.token, worklog2, item1, 30, "2027-01-04", "actor")
	log(env.token, worklog3, item2, 45, "2027-01-10", "actor")
	log(env.reviewer, "0193a5e0-0000-7000-8000-00000000fe04", item1, 20, "2027-01-05", "actor")
	log(env.agent, "0193a5e0-0000-7000-8000-00000000fe05", item1, 5, "2027-01-05", "actor")
	log(env.agent, "0193a5e0-0000-7000-8000-00000000fe06", item1, 15, "2027-01-05", "principal")
	// Just outside the week.
	log(env.token, "0193a5e0-0000-7000-8000-00000000fe07", item1, 600, "2027-01-03", "actor")
	log(env.token, "0193a5e0-0000-7000-8000-00000000fe08", item1, 600, "2027-01-11", "actor")
	return env
}

func TestTimesheet_AddsUpPerPersonProjectAndDay(t *testing.T) {
	env := newTimesheetEnv(t)
	me, them, agent := testHumanID+" ", reviewerID+" ", testAgentID+" "
	all := map[string]int64{
		me + newProject + " 2027-01-04":       90,
		me + newProject + " 2027-01-05":       15, // logged by the agent
		me + timesheetProject + " 2027-01-10": 45,
		them + newProject + " 2027-01-05":     20,
		agent + newProject + " 2027-01-05":    5,
	}
	only := func(keep func(string) bool) map[string]int64 {
		out := maps.Clone(all)
		maps.DeleteFunc(out, func(k string, _ int64) bool { return !keep(k) })
		return out
	}
	tests := []struct {
		name, query string
		want        map[string]int64
	}{
		{"everyone", "", all},
		{"one project", "&project_id=" + timesheetProject, only(func(k string) bool { return k == me+timesheetProject+" 2027-01-10" })},
		{"one person", "&spent_by=" + reviewerID, only(func(k string) bool { return k == them+newProject+" 2027-01-05" })},
		{"two actors", "&spent_by=" + reviewerID + "," + testAgentID, only(func(k string) bool {
			return k == them+newProject+" 2027-01-05" || k == agent+newProject+" 2027-01-05"
		})},
		{"nobody", "&spent_by=" + item1, map[string]int64{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := env.timesheet(t, env.token, timesheetWeek+tt.query)
			if !maps.Equal(got, tt.want) {
				t.Fatalf("timesheet = %v, want %v", got, tt.want)
			}
			// The entries behind it add up to the same.
			sums := map[string]int64{}
			entries, _ := env.timesheetEntries(t, env.token, timesheetWeek+tt.query)
			for _, e := range entries {
				sums[e.Worklog.SpentByActorID+" "+e.ProjectID+" "+e.Worklog.SpentOn] += int64(e.Worklog.Minutes)
			}
			if !maps.Equal(sums, tt.want) {
				t.Fatalf("entries add up to %v, want %v", sums, tt.want)
			}
		})
	}
}

func TestTimesheetEntries_PageLatestDayFirst(t *testing.T) {
	env := newTimesheetEnv(t)
	first, next := env.timesheetEntries(t, env.token, timesheetWeek+"&limit=4")
	if len(first) != 4 || next == nil {
		t.Fatalf("first page = %d entries, next %v", len(first), next)
	}
	if e := first[0]; e.Worklog.ID != worklog3 || e.ItemRef != "OTH-1" || e.ItemTitle != "Elsewhere" || e.ProjectID != timesheetProject {
		t.Fatalf("latest entry = %+v", e)
	}
	rest, next := env.timesheetEntries(t, env.token, timesheetWeek+"&limit=4&cursor="+*next)
	if len(rest) != 2 || next != nil {
		t.Fatalf("second page = %d entries, next %v", len(rest), next)
	}
	days := []string{}
	for _, e := range slices.Concat(first, rest) {
		days = append(days, e.Worklog.SpentOn)
	}
	if !slices.Equal(days, []string{"2027-01-10", "2027-01-05", "2027-01-05", "2027-01-05", "2027-01-04", "2027-01-04"}) {
		t.Fatalf("days = %v", days)
	}
}

func TestTimesheet_BadRequests(t *testing.T) {
	env := newProposalsEnv(t)
	for _, query := range []string{
		"", "?from=2027-01-04", "?to=2027-01-04", "?from=2027-02-30&to=2027-03-01", "?from=2027-01-05&to=2027-01-04",
		"?from=2027-01-01&to=2028-01-02", timesheetWeek + "&project_id=nope", timesheetWeek + "&spent_by=",
	} {
		for _, path := range []string{"/v1/timesheet", "/v1/timesheet/entries"} {
			assertProblem(t, env.get(path+query, "Bearer "+env.token), 400, "problem.bad_request")
		}
	}
	// A whole leap year fits.
	env.timesheet(t, env.token, "?from=2028-01-01&to=2028-12-31")
}

// Time on a confidential item shows up only for those who can see the item:
// not in the totals, the rows or the entries.
func TestTimesheet_ConfidentialItemsDontLeak(t *testing.T) {
	env := newTimesheetEnv(t)
	reviewer := env.issue(t, reviewerID, "", "items:read", "items:write", "confidential:read")
	if _, total := env.timesheet(t, reviewer, timesheetWeek); total != 175 {
		t.Fatalf("total before = %d", total)
	}
	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item1, "confidential": true, "embargo_until": nil}))
	cells, total := env.timesheet(t, reviewer, timesheetWeek)
	if total != 45 || len(cells) != 1 {
		t.Fatalf("the reviewer sees %v", cells)
	}
	// Not even their own time, which would confirm that the item exists.
	if cells, _ := env.timesheet(t, reviewer, timesheetWeek+"&spent_by="+reviewerID); len(cells) != 0 {
		t.Fatalf("the reviewer's own time = %v", cells)
	}
	if entries, _ := env.timesheetEntries(t, reviewer, timesheetWeek); len(entries) != 1 || entries[0].ItemRef != "OTH-1" {
		t.Fatalf("the reviewer's entries = %+v", entries)
	}
	if _, total := env.timesheet(t, env.token, timesheetWeek); total != 175 {
		t.Fatalf("the creator's total = %d", total)
	}
}
