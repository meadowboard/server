package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func (e *itemsEnv) insights(t *testing.T, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/insights/series", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	return rec
}

func seriesValues(t *testing.T, rec *httptest.ResponseRecorder) ([]map[string]*float64, insightSeriesJSON) {
	t.Helper()
	var out insightSeriesJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("series = %d %s", rec.Code, rec.Body)
	}
	values := []map[string]*float64{}
	for _, p := range out.Points {
		values = append(values, p.Values)
	}
	return values, out
}

func num(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestInsightSeries(t *testing.T) {
	env := newItemsEnv(t)
	start := env.clock.Now().UTC()
	day := func(n int) string { return start.AddDate(0, 0, n).Format(time.DateOnly) }
	items := []string{"0193a5e0-0000-7000-8000-0000000e0001", "0193a5e0-0000-7000-8000-0000000e0002", "0193a5e0-0000-7000-8000-0000000e0003"}
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": items[0], "project_id": newProject, "title": "a", "estimate": 3}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": items[1], "project_id": newProject, "title": "b", "estimate": 5}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": items[2], "project_id": newProject, "title": "secret", "confidential": true}))
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": items[0], "status_id": env.statuses["in_progress"]}))
	env.clock.Advance(30 * time.Hour)
	env.token = env.issue(t, testHumanID, "", "items:write", "items:read", "confidential:read") // tokens expire
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": items[0], "status_id": env.statuses["done"]}))
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": items[2], "status_id": env.statuses["done"]}))
	env.clock.Advance(24 * time.Hour)
	env.token = env.issue(t, testHumanID, "", "items:write", "items:read", "confidential:read") // tokens expire

	burnUp := map[string]any{"chart": "burn_up", "from": day(0), "to": day(5)}
	values, out := seriesValues(t, env.insights(t, env.token, burnUp))
	// Today is day 2, so days 3-5 are left out.
	if out.Items != 3 || len(values) != 3 || out.Interval != "day" || out.Measure != "count" || out.TimeZone != "UTC" {
		t.Fatalf("series = %+v", out)
	}
	for i, want := range [][2]float64{{3, 0}, {3, 2}, {3, 2}} {
		if *values[i]["scope"] != want[0] || *values[i]["completed"] != want[1] {
			t.Errorf("day %d = scope %v completed %v, want %v", i, *values[i]["scope"], *values[i]["completed"], want)
		}
	}
	// Without confidential:read the confidential item is not charted.
	reader := env.issue(t, testHumanID, "", "items:read")
	values, out = seriesValues(t, env.insights(t, reader, burnUp))
	if out.Items != 2 || *values[1]["scope"] != 2 || *values[1]["completed"] != 1 {
		t.Fatalf("without confidential:read = %+v", out)
	}
	// By estimate, with a filter.
	burnUp["measure"] = "estimate"
	burnUp["filter"] = map[string]any{"field": "confidential", "op": "eq", "value": false}
	values, _ = seriesValues(t, env.insights(t, env.token, burnUp))
	if *values[1]["scope"] != 8 || *values[1]["completed"] != 3 {
		t.Fatalf("by estimate = %v %v", *values[1]["scope"], *values[1]["completed"])
	}

	values, _ = seriesValues(t, env.insights(t, env.token, map[string]any{"chart": "cumulative_flow", "from": day(0), "to": day(1)}))
	if *values[0]["in_progress"] != 1 || *values[0]["done"] != 0 || *values[1]["done"] != 2 || len(values[1]) != 6 {
		t.Fatalf("cumulative flow = %v", values)
	}

	// Cycle time: item a took 30 hours and finished on day 1; the secret
	// item went straight to done and has none.
	values, _ = seriesValues(t, env.insights(t, env.token, map[string]any{"chart": "cycle_time", "from": day(0), "to": day(6), "interval": "week"}))
	if len(values) != 1 || *values[0]["completed"] != 1 || num(values[0]["p50_hours"]) != 30.0 || num(values[0]["p85_hours"]) != 30.0 {
		t.Fatalf("cycle time = %v", values)
	}
	// Daily buckets, with a summary over the whole range.
	_, out = seriesValues(t, env.insights(t, env.token, map[string]any{"chart": "cycle_time", "from": day(0), "to": day(6)}))
	if s := out.Summary; len(s) != 3 || *s["completed"] != 1 || num(s["p85_hours"]) != 30.0 {
		t.Fatalf("cycle time summary = %v", out.Summary)
	}

	// Flow counts item a, which went from in progress straight to done.
	values, _ = seriesValues(t, env.insights(t, env.token, map[string]any{"chart": "flow", "from": day(0), "to": day(1)}))
	if *values[1]["completed"] != 1 || *values[1]["by_agents"] != 0 || *values[1]["first_pass"] != 0 || num(values[1]["lead_p50_hours"]) != 30.0 || values[1]["review_p50_hours"] != nil || len(values[1]) != 7 {
		t.Fatalf("flow = %v", values)
	}

	for name, body := range map[string]map[string]any{
		"chart":     {"chart": "pie", "from": day(0), "to": day(1)},
		"to":        {"chart": "burn_up", "from": day(1), "to": day(0)},
		"too long":  {"chart": "burn_up", "from": day(0), "to": day(400)},
		"time zone": {"chart": "burn_up", "from": day(0), "to": day(1), "time_zone": "Mars/Olympus"},
		"interval":  {"chart": "burn_up", "from": day(0), "to": day(1), "interval": "month"},
	} {
		t.Run(name, func(t *testing.T) {
			assertProblem(t, env.insights(t, env.token, body), 400, "problem.bad_request")
		})
	}
	assertProblem(t, env.insights(t, env.token, map[string]any{"chart": "burn_up", "from": day(0), "to": day(1), "filter": map[string]any{"field": "nope"}}), 400, "filter.invalid")
	// A token without items:read is refused.
	assertProblem(t, env.insights(t, env.issue(t, testHumanID, "", "projects:read"), burnUp), 403, "permission.scope_missing")
}

func TestInsightFlow_CountsAgentWork(t *testing.T) {
	env := newProposalsEnv(t)
	env.setAutonomy(t, "auto")
	env.agent = env.issue(t, testAgentID, testHumanID, "items:read", "items:write")
	day := env.clock.Now().UTC().Format(time.DateOnly)
	decodeResult(t, env.send(t, "createStatus", map[string]any{"status_id": statusReview, "project_id": newProject, "name": "In review", "category": "review"}))
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["todo"]}))
	decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": statusReview}))
	env.clock.Advance(2 * time.Hour)
	env.reviewer = env.issue(t, reviewerID, "", "items:read", "items:write") // tokens expire
	env.token = env.issue(t, testHumanID, "", "items:write", "items:read")
	decodeResult(t, env.as(t, env.reviewer, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}))
	values, _ := seriesValues(t, env.insights(t, env.token, map[string]any{"chart": "flow", "from": day, "to": day}))
	if *values[0]["completed"] != 1 || *values[0]["by_agents"] != 1 || *values[0]["first_pass"] != 1 || num(values[0]["review_p50_hours"]) != 2.0 {
		t.Fatalf("flow = %v", values)
	}
}
