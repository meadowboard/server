package insights

import (
	"fmt"
	"testing"
	"time"
)

func TestFlow(t *testing.T) {
	tr := func(at time.Time, cat, kind string) Transition {
		return Transition{At: at, Category: cat, ActorKind: kind}
	}
	tests := []struct {
		name string
		item Item
		want string // flowStats formatted, or "-" when not counted
	}{
		{"not done", Item{Transitions: []Transition{tr(at(1, 0), "todo", "human"), tr(at(1, 5), "review", "agent")}}, "-"},
		{"never ready", Item{Transitions: []Transition{tr(at(1, 0), "backlog", "human"), tr(at(2, 0), "done", "human")}}, "-"},
		{"first pass by an agent", Item{Transitions: []Transition{
			tr(at(1, 0), "backlog", "human"), tr(at(1, 2), "todo", "human"), tr(at(1, 3), "in_progress", "agent"),
			tr(at(1, 5), "review", "agent"), tr(at(1, 9), "done", "human")}},
			"lead=7h0m0s review=4h0m0s reviewed=true reworked=false agent=true"},
		{"reworked, resubmitted by a person", Item{Transitions: []Transition{
			tr(at(1, 0), "todo", "human"), tr(at(1, 1), "review", "agent"), tr(at(1, 3), "in_progress", "human"),
			tr(at(1, 4), "review", "human"), tr(at(1, 5), "review", "human"), tr(at(1, 6), "done", "human")}},
			"lead=6h0m0s review=4h0m0s reviewed=true reworked=true agent=false"},
		{"done without review", Item{Transitions: []Transition{tr(at(1, 0), "todo", "human"), tr(at(1, 1), "done", "agent")}},
			"lead=1h0m0s review=0s reviewed=false reworked=false agent=true"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, ok := tt.item.flow()
			got := "-"
			if ok {
				got = fmt.Sprintf("lead=%v review=%v reviewed=%v reworked=%v agent=%v", s.lead, s.review, s.reviewed, s.reworked, s.byAgent)
			}
			if got != tt.want {
				t.Fatalf("flow = %s, want %s", got, tt.want)
			}
		})
	}

	buckets, _ := Buckets(day(1), day(2), 1, time.UTC, at(30, 0))
	items := []Item{
		{Transitions: []Transition{tr(at(1, 0), "todo", "human"), tr(at(1, 2), "review", "agent"), tr(at(1, 4), "done", "human")}},
		{Transitions: []Transition{tr(at(1, 0), "todo", "human"), tr(at(1, 1), "review", "agent"), tr(at(1, 2), "todo", "human"),
			tr(at(1, 3), "review", "agent"), tr(at(1, 9), "done", "human")}},
		{Transitions: []Transition{tr(at(1, 0), "todo", "human"), tr(at(1, 6), "done", "human")}},
	}
	got := Series(Flow, items, buckets, true)
	want := []string{
		"by_agents=2 completed=3 first_pass=1 lead_p50_hours=6 lead_p85_hours=9 review_p50_hours=2 reworked=1",
		"by_agents=0 completed=0 first_pass=0 lead_p50_hours=nil lead_p85_hours=nil review_p50_hours=nil reworked=0",
	}
	for i, p := range got {
		s := ""
		for _, k := range []string{"by_agents", "completed", "first_pass", "lead_p50_hours", "lead_p85_hours", "review_p50_hours", "reworked"} {
			if s != "" {
				s += " "
			}
			if v := p.Values[k]; v == nil {
				s += k + "=nil"
			} else {
				s += fmt.Sprintf("%s=%v", k, *v)
			}
		}
		if s != want[i] {
			t.Errorf("point %d = %s, want %s", i, s, want[i])
		}
	}
}
