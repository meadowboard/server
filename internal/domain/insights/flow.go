package insights

import (
	"slices"
	"time"
)

// flowStats is how a completed item flowed (specs/insights.md, flow).
type flowStats struct {
	done     time.Time
	lead     time.Duration // from ready (or started) to done
	review   time.Duration // time spent in review
	reviewed bool          // it was in review before done
	reworked bool          // it went back from review to earlier work
	byAgent  bool          // an agent submitted the work
}

// flow returns how the item flowed, or false when it is not done or was
// never ready, started or in review before it was completed.
func (it Item) flow() (flowStats, bool) {
	n := len(it.Transitions)
	if n == 0 || it.Transitions[n-1].Category != "done" {
		return flowStats{}, false
	}
	done := n - 1
	for done > 0 && it.Transitions[done-1].Category == "done" {
		done--
	}
	start := slices.IndexFunc(it.Transitions[:done], func(tr Transition) bool {
		return tr.Category == "todo" || tr.Category == "in_progress" || tr.Category == "review"
	})
	if start < 0 {
		return flowStats{}, false
	}
	s := flowStats{done: it.Transitions[done].At, lead: it.Transitions[done].At.Sub(it.Transitions[start].At)}
	submitted := it.Transitions[done]
	for i := start; i < done; i++ {
		tr, next := it.Transitions[i], it.Transitions[i+1]
		if tr.Category != "review" {
			continue
		}
		s.reviewed = true
		s.review += next.At.Sub(tr.At)
		if next.Category != "review" && next.Category != "done" {
			s.reworked = true
		}
		if i == 0 || it.Transitions[i-1].Category != "review" {
			submitted = tr
		}
	}
	s.byAgent = submitted.ActorKind == "agent"
	return s, true
}

// flowSeries counts, for each bucket, the items completed in it and how
// they flowed.
func flowSeries(items []Item, buckets []Bucket) []Point {
	type acc struct {
		completed, byAgents, firstPass, reworked float64
		lead, review                             []float64
	}
	accs := make([]acc, len(buckets))
	for _, it := range items {
		s, ok := it.flow()
		if !ok {
			continue
		}
		for i, b := range buckets {
			if (!s.done.Before(b.Start) && s.done.Before(b.End)) || (s.done.Equal(b.End) && i == len(buckets)-1) {
				a := &accs[i]
				a.completed++
				a.lead = append(a.lead, s.lead.Hours())
				if s.byAgent {
					a.byAgents++
				}
				if s.reviewed {
					a.review = append(a.review, s.review.Hours())
					if s.reworked {
						a.reworked++
					} else {
						a.firstPass++
					}
				}
				break
			}
		}
	}
	out := make([]Point, 0, len(buckets))
	for i, b := range buckets {
		a := accs[i]
		slices.Sort(a.lead)
		slices.Sort(a.review)
		out = append(out, Point{Date: b.Date, Values: map[string]*float64{
			"completed":        value(a.completed),
			"by_agents":        value(a.byAgents),
			"first_pass":       value(a.firstPass),
			"reworked":         value(a.reworked),
			"lead_p50_hours":   percentile(a.lead, 50),
			"lead_p85_hours":   percentile(a.lead, 85),
			"review_p50_hours": percentile(a.review, 50),
		}})
	}
	return out
}
