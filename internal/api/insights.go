package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/domain/filter"
	"github.com/meadowboard/server/internal/domain/insights"
	"github.com/meadowboard/server/internal/store"
)

// maxInsightItems is the most items a chart may cover (specs/insights.md).
const maxInsightItems = 10000

type insightQueryJSON struct {
	Chart           string          `json:"chart"`
	Filter          json.RawMessage `json:"filter"`
	IncludeArchived bool            `json:"include_archived"`
	From            string          `json:"from"`
	To              string          `json:"to"`
	Interval        string          `json:"interval"`
	TimeZone        string          `json:"time_zone"`
	Today           *string         `json:"today"`
	Measure         string          `json:"measure"`
}

type insightPointJSON struct {
	Date   string              `json:"date"`
	Values map[string]*float64 `json:"values"`
}

type insightSeriesJSON struct {
	Chart    string              `json:"chart"`
	Interval string              `json:"interval"`
	Measure  string              `json:"measure"`
	TimeZone string              `json:"time_zone"`
	Items    int                 `json:"items"`
	Points   []insightPointJSON  `json:"points"`
	Summary  map[string]*float64 `json:"summary,omitempty"`
}

// getInsightSeries implements POST /v1/insights/series (specs/insights.md).
func (a *API) getInsightSeries(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "items:read")
	if !ok {
		return
	}
	var body insightQueryJSON
	if !a.decodeJSONBody(w, r, &body, false) {
		return
	}
	bad := func(pointer string) {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", pointer)
	}
	switch body.Chart {
	case insights.BurnUp, insights.CumulativeFlow, insights.CycleTime, insights.Flow:
	default:
		bad("/chart")
		return
	}
	step := 1
	switch body.Interval {
	case "", "day":
		body.Interval = "day"
	case "week":
		step = 7
	default:
		bad("/interval")
		return
	}
	switch body.Measure {
	case "":
		body.Measure = "count"
	case "count", "estimate":
	default:
		bad("/measure")
		return
	}
	if body.TimeZone == "" {
		body.TimeZone = "UTC"
	}
	loc, err := time.LoadLocation(body.TimeZone)
	if err != nil || body.TimeZone == "Local" || len(body.TimeZone) > 64 {
		bad("/time_zone")
		return
	}
	from, err := time.Parse(time.DateOnly, body.From)
	if err != nil {
		bad("/from")
		return
	}
	to, err := time.Parse(time.DateOnly, body.To)
	if err != nil || to.Before(from) {
		bad("/to")
		return
	}
	now := a.opts.Clock.Now()
	local := now.In(loc)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	if body.Today != nil {
		if today, err = time.Parse(time.DateOnly, *body.Today); err != nil {
			bad("/today")
			return
		}
	}
	buckets, ok := insights.Buckets(from, to, step, loc, now)
	if !ok {
		bad("/to")
		return
	}
	raw := body.Filter
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		raw = json.RawMessage(`{"all":[]}`)
	}
	v := p.Viewer(now)
	f, err := filter.Parse(raw, filter.Moment{Today: today, Now: now, Me: v.ActorID})
	var invalid *filter.Error
	if errors.As(err, &invalid) {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "filter.invalid", invalid.Pointer)
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	items, err := ws.DB.InsightItems(r.Context(), v, f, body.IncludeArchived, maxInsightItems)
	if errors.Is(err, store.ErrTooManyItems) {
		writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "insight.too_many_items")
		return
	} else if err != nil {
		a.internalError(w, r, "insight series", err)
		return
	}
	out := insightSeriesJSON{Chart: body.Chart, Interval: body.Interval, Measure: body.Measure, TimeZone: body.TimeZone,
		Items: len(items), Points: []insightPointJSON{}}
	for _, pt := range insights.Series(body.Chart, items, buckets, body.Measure == "estimate") {
		out.Points = append(out.Points, insightPointJSON{Date: pt.Date.Format(time.DateOnly), Values: pt.Values})
	}
	out.Summary = insights.Summary(body.Chart, items, buckets, body.Measure == "estimate")
	writeJSON(w, http.StatusOK, out)
}
