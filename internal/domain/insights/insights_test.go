package insights

import (
	"testing"
	"time"
)

func day(d int) time.Time { return time.Date(2026, 11, d, 0, 0, 0, 0, time.UTC) }

func at(d, h int) time.Time { return day(d).Add(time.Duration(h) * time.Hour) }

func ptr(i int) *int { return &i }

func TestBuckets(t *testing.T) {
	prague, _ := time.LoadLocation("Europe/Prague")
	tests := []struct {
		name     string
		from, to time.Time
		step     int
		loc      *time.Location
		now      time.Time
		want     []Bucket
		ok       bool
	}{
		{"days", day(1), day(3), 1, time.UTC, at(30, 0), []Bucket{
			{day(1), day(1), day(2)}, {day(2), day(2), day(3)}, {day(3), day(3), day(4)}}, true},
		{"weeks with a short last one", day(1), day(10), 7, time.UTC, at(30, 0), []Bucket{
			{day(1), day(1), day(8)}, {day(8), day(8), day(11)}}, true},
		{"future buckets left out, current one ends now", day(1), day(5), 1, time.UTC, at(2, 6), []Bucket{
			{day(1), day(1), day(2)}, {day(2), day(2), at(2, 6)}}, true},
		{"time zone", day(1), day(1), 1, prague, at(30, 0), []Bucket{
			{day(1), time.Date(2026, 11, 1, 0, 0, 0, 0, prague), time.Date(2026, 11, 2, 0, 0, 0, 0, prague)}}, true},
		{"empty range", day(2), day(1), 1, time.UTC, at(30, 0), nil, false},
		{"too many", day(1), day(1).AddDate(0, 0, 366), 1, time.UTC, at(30, 0), nil, false},
		{"366 is fine", day(1), day(1).AddDate(0, 0, 365), 7, time.UTC, day(1), []Bucket{{day(1), day(1), day(1)}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Buckets(tt.from, tt.to, tt.step, tt.loc, tt.now)
			if ok != tt.ok || len(got) != len(tt.want) {
				t.Fatalf("Buckets = %v, %v; want %v, %v", got, ok, tt.want, tt.ok)
			}
			for i := range got {
				if !got[i].Date.Equal(tt.want[i].Date) || !got[i].Start.Equal(tt.want[i].Start) || !got[i].End.Equal(tt.want[i].End) {
					t.Errorf("bucket %d = %v, want %v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

// Three items over days 1-4: A is done on day 2 after starting on day 1,
// B is created on day 2 and cancelled on day 3, C goes straight to done
// on day 3.
var items = []Item{
	{CreatedAt: at(1, 1), Estimate: ptr(3), Transitions: []Transition{{At: at(1, 1), Category: "todo"}, {At: at(1, 10), Category: "in_progress"}, {At: at(2, 10), Category: "done"}}},
	{CreatedAt: at(2, 1), Transitions: []Transition{{At: at(2, 1), Category: "backlog"}, {At: at(3, 5), Category: "cancelled"}}},
	{CreatedAt: at(1, 2), Estimate: ptr(5), Transitions: []Transition{{At: at(1, 2), Category: "todo"}, {At: at(3, 5), Category: "done"}}},
}

func TestSeries(t *testing.T) {
	buckets, _ := Buckets(day(1), day(4), 1, time.UTC, at(30, 0))
	tests := []struct {
		name       string
		chart      string
		byEstimate bool
		want       []map[string]any // nil for a null value
	}{
		{"burn-up", BurnUp, false, []map[string]any{
			{"scope": 2.0, "completed": 0.0}, {"scope": 3.0, "completed": 1.0}, {"scope": 2.0, "completed": 2.0}, {"scope": 2.0, "completed": 2.0}}},
		{"burn-up by estimate", BurnUp, true, []map[string]any{
			{"scope": 8.0, "completed": 0.0}, {"scope": 8.0, "completed": 3.0}, {"scope": 8.0, "completed": 8.0}, {"scope": 8.0, "completed": 8.0}}},
		{"cumulative flow", CumulativeFlow, false, []map[string]any{
			{"backlog": 0.0, "todo": 1.0, "in_progress": 1.0, "review": 0.0, "done": 0.0, "cancelled": 0.0},
			{"backlog": 1.0, "todo": 1.0, "in_progress": 0.0, "review": 0.0, "done": 1.0, "cancelled": 0.0},
			{"backlog": 0.0, "todo": 0.0, "in_progress": 0.0, "review": 0.0, "done": 2.0, "cancelled": 1.0},
			{"backlog": 0.0, "todo": 0.0, "in_progress": 0.0, "review": 0.0, "done": 2.0, "cancelled": 1.0}}},
		{"cycle time skips items never started", CycleTime, true, []map[string]any{
			{"completed": 0.0, "p50_hours": nil, "p85_hours": nil},
			{"completed": 1.0, "p50_hours": 24.0, "p85_hours": 24.0},
			{"completed": 0.0, "p50_hours": nil, "p85_hours": nil},
			{"completed": 0.0, "p50_hours": nil, "p85_hours": nil}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Series(tt.chart, items, buckets, tt.byEstimate)
			if len(got) != len(tt.want) {
				t.Fatalf("got %d points, want %d", len(got), len(tt.want))
			}
			for i, p := range got {
				if !p.Date.Equal(buckets[i].Date) || len(p.Values) != len(tt.want[i]) {
					t.Fatalf("point %d = %v", i, p)
				}
				for k, w := range tt.want[i] {
					v, ok := p.Values[k]
					if !ok || (w == nil) != (v == nil) || (v != nil && *v != w.(float64)) {
						t.Errorf("point %d %s = %v, want %v", i, k, v, w)
					}
				}
			}
		})
	}
}

func TestSummary(t *testing.T) {
	buckets, _ := Buckets(day(1), day(4), 1, time.UTC, at(30, 0))
	got := Summary(CycleTime, items, buckets, false)
	if *got["completed"] != 1 || *got["p50_hours"] != 24 || *got["p85_hours"] != 24 {
		t.Errorf("cycle time summary = %v", got)
	}
	// The state at the end of the range, like the last point.
	got = Summary(BurnUp, items, buckets, false)
	if *got["scope"] != 2 || *got["completed"] != 2 {
		t.Errorf("burn-up summary = %v", got)
	}
	if got := Summary(CycleTime, items, nil, false); got != nil {
		t.Errorf("summary of no buckets = %v", got)
	}
}

func TestCycleTimeReopened(t *testing.T) {
	// Done, reopened, done again: completed at the last entry into done,
	// started at the first entry into in_progress.
	it := Item{CreatedAt: at(1, 0), Transitions: []Transition{{At: at(1, 0), Category: "todo"}, {At: at(1, 2), Category: "in_progress"}, {At: at(1, 4), Category: "done"},
		{At: at(1, 5), Category: "in_progress"}, {At: at(1, 8), Category: "done"}}}
	done, d, ok := it.cycle()
	if !ok || !done.Equal(at(1, 8)) || d != 6*time.Hour {
		t.Fatalf("cycle = %v %v %v", done, d, ok)
	}
}

func TestCycleTimeStartsInReview(t *testing.T) {
	// An item that skips in_progress is started when it enters review.
	it := Item{CreatedAt: at(1, 0), Transitions: []Transition{{At: at(1, 0), Category: "todo"}, {At: at(1, 3), Category: "review"}, {At: at(1, 7), Category: "done"}}}
	done, d, ok := it.cycle()
	if !ok || !done.Equal(at(1, 7)) || d != 4*time.Hour {
		t.Fatalf("cycle = %v %v %v", done, d, ok)
	}
}

func TestPercentile(t *testing.T) {
	hours := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	if p := percentile(hours, 50); *p != 5 {
		t.Errorf("p50 = %v", *p)
	}
	if p := percentile(hours, 85); *p != 9 {
		t.Errorf("p85 = %v", *p)
	}
	if p := percentile([]float64{1.26}, 85); *p != 1.3 {
		t.Errorf("rounded = %v", *p)
	}
}
