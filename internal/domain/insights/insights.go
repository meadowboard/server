// Package insights computes chart series from item histories
// (specs/insights.md). It takes the histories and the bucket boundaries
// from the caller, so it stays free of clocks and storage.
package insights

import (
	"math"
	"slices"
	"time"
)

// MaxBuckets is the most buckets a chart may have.
const MaxBuckets = 366

// The charts.
const (
	BurnUp         = "burn_up"
	CumulativeFlow = "cumulative_flow"
	CycleTime      = "cycle_time"
	Flow           = "flow"
)

// Categories are the status categories, in workflow order.
var Categories = []string{"backlog", "todo", "in_progress", "review", "done", "cancelled"}

// Transition is an item entering a status category.
type Transition struct {
	At       time.Time
	Category string
	// ActorKind is the kind of actor that made the change (human, agent
	// or app), empty when unknown.
	ActorKind string
}

// Item is an item's history: when it was created, its estimate, and the
// categories it entered, oldest first. The first transition is at its
// creation.
type Item struct {
	CreatedAt   time.Time
	Estimate    *int
	Transitions []Transition
}

// Bucket is a slice of the charted range: its first day, when it begins,
// and the instant at which its state is read (its end, or now).
type Bucket struct {
	Date  time.Time
	Start time.Time
	End   time.Time
}

// Point is one bucket's values. A nil value is a value that does not
// exist, such as a percentile of nothing.
type Point struct {
	Date   time.Time
	Values map[string]*float64
}

// Buckets splits the days from..to (inclusive, dates at midnight UTC) into
// buckets of step days in loc, leaving out buckets that start after now.
// Each bucket's state is read at its end, or at now when that is earlier.
// It returns false when the range is empty or has more than MaxBuckets
// buckets.
func Buckets(from, to time.Time, step int, loc *time.Location, now time.Time) ([]Bucket, bool) {
	if to.Before(from) || step < 1 {
		return nil, false
	}
	days := int(to.Sub(from).Hours()/24) + 1
	if (days+step-1)/step > MaxBuckets {
		return nil, false
	}
	midnight := func(d time.Time) time.Time {
		return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
	}
	out := []Bucket{}
	for d := from; !d.After(to); d = d.AddDate(0, 0, step) {
		next := d.AddDate(0, 0, step)
		if last := to.AddDate(0, 0, 1); next.After(last) {
			next = last
		}
		b := Bucket{Date: d, Start: midnight(d), End: midnight(next)}
		if b.Start.After(now) {
			break
		}
		if b.End.After(now) {
			b.End = now
		}
		out = append(out, b)
	}
	return out, true
}

// categoryAt returns the item's category at t, or "" when it did not
// exist yet.
func (it Item) categoryAt(t time.Time) string {
	if it.CreatedAt.After(t) || len(it.Transitions) == 0 {
		return ""
	}
	c := it.Transitions[0].Category
	for _, tr := range it.Transitions[1:] {
		if tr.At.After(t) {
			break
		}
		c = tr.Category
	}
	return c
}

func (it Item) weight(byEstimate bool) float64 {
	if !byEstimate {
		return 1
	}
	if it.Estimate == nil {
		return 0
	}
	return float64(*it.Estimate)
}

// cycle returns when the item was completed and how long it took, or
// false when it is not done or was never started (never in progress or
// in review).
func (it Item) cycle() (time.Time, time.Duration, bool) {
	n := len(it.Transitions)
	if n == 0 || it.Transitions[n-1].Category != "done" {
		return time.Time{}, 0, false
	}
	done := n - 1
	for done > 0 && it.Transitions[done-1].Category == "done" {
		done--
	}
	for _, tr := range it.Transitions[:done] {
		if tr.Category == "in_progress" || tr.Category == "review" {
			return it.Transitions[done].At, it.Transitions[done].At.Sub(tr.At), true
		}
	}
	return time.Time{}, 0, false
}

// Series computes a chart over the buckets. byEstimate sums estimates
// instead of counting items; cycle time always counts.
func Series(chart string, items []Item, buckets []Bucket, byEstimate bool) []Point {
	out := make([]Point, 0, len(buckets))
	if chart == Flow {
		return flowSeries(items, buckets)
	}
	if chart == CycleTime {
		hours := make([][]float64, len(buckets))
		for _, it := range items {
			at, d, ok := it.cycle()
			if !ok {
				continue
			}
			for i, b := range buckets {
				if (!at.Before(b.Start) && at.Before(b.End)) || (at.Equal(b.End) && i == len(buckets)-1) {
					hours[i] = append(hours[i], d.Hours())
					break
				}
			}
		}
		for i, b := range buckets {
			slices.Sort(hours[i])
			out = append(out, Point{Date: b.Date, Values: map[string]*float64{
				"completed": value(float64(len(hours[i]))),
				"p50_hours": percentile(hours[i], 50),
				"p85_hours": percentile(hours[i], 85),
			}})
		}
		return out
	}
	for _, b := range buckets {
		sums := map[string]float64{}
		for _, it := range items {
			if c := it.categoryAt(b.End); c != "" {
				sums[c] += it.weight(byEstimate)
			}
		}
		values := map[string]*float64{}
		if chart == BurnUp {
			values["scope"] = value(sums["backlog"] + sums["todo"] + sums["in_progress"] + sums["review"] + sums["done"])
			values["completed"] = value(sums["done"])
		} else {
			for _, c := range Categories {
				values[c] = value(sums[c])
			}
		}
		out = append(out, Point{Date: b.Date, Values: values})
	}
	return out
}

// Summary computes the chart's values over all the buckets as if they
// were one: the percentiles of everything completed in the range, or the
// state at its end. It returns nil when there are no buckets.
func Summary(chart string, items []Item, buckets []Bucket, byEstimate bool) map[string]*float64 {
	if len(buckets) == 0 {
		return nil
	}
	whole := Bucket{Date: buckets[0].Date, Start: buckets[0].Start, End: buckets[len(buckets)-1].End}
	return Series(chart, items, []Bucket{whole}, byEstimate)[0].Values
}

func value(f float64) *float64 { return &f }

// percentile returns the nearest-rank percentile of sorted hours, to one
// decimal, or nil for no hours.
func percentile(sorted []float64, p int) *float64 {
	if len(sorted) == 0 {
		return nil
	}
	rank := int(math.Ceil(float64(p) / 100 * float64(len(sorted))))
	return value(math.Round(sorted[max(rank, 1)-1]*10) / 10)
}
