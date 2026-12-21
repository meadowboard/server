package domain

import (
	"testing"
	"time"
)

func TestRecurrenceNextDueOn(t *testing.T) {
	day := func(s string) time.Time {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	tests := []struct {
		name                 string
		frequency            string
		interval             int
		anchor, after, today string
		want                 string
	}{
		{"daily", Daily, 1, "2026-03-01", "2026-03-01", "2026-03-01", "2026-03-02"},
		{"every three days", Daily, 3, "2026-03-01", "2026-03-01", "2026-03-01", "2026-03-04"},
		{"weekly", Weekly, 1, "2026-03-02", "2026-03-02", "2026-03-01", "2026-03-09"},
		{"every two weeks", Weekly, 2, "2026-03-02", "2026-03-02", "2026-03-02", "2026-03-16"},
		{"finished late skips past days", Weekly, 1, "2026-03-02", "2026-03-02", "2026-03-20", "2026-03-23"},
		{"due today counts", Weekly, 1, "2026-03-02", "2026-03-02", "2026-03-16", "2026-03-16"},
		{"finished early keeps the next day", Weekly, 1, "2026-03-02", "2026-03-09", "2026-03-01", "2026-03-16"},
		{"monthly on the 31st falls on the last day", Monthly, 1, "2026-01-31", "2026-01-31", "2026-01-31", "2026-02-28"},
		{"then goes back to the 31st", Monthly, 1, "2026-01-31", "2026-02-28", "2026-02-28", "2026-03-31"},
		{"leap years", Monthly, 1, "2028-01-30", "2028-01-30", "2028-01-30", "2028-02-29"},
		{"quarterly", Monthly, 3, "2026-01-15", "2026-01-15", "2026-01-15", "2026-04-15"},
		{"yearly on 29 February", Yearly, 1, "2028-02-29", "2028-02-29", "2028-02-29", "2029-02-28"},
		{"yearly back to the 29th", Yearly, 1, "2028-02-29", "2031-02-28", "2031-02-28", "2032-02-29"},
		{"an old daily anchor", Daily, 1, "2020-01-01", "2026-03-01", "2026-03-10", "2026-03-10"},
		{"an old monthly anchor", Monthly, 1, "2020-01-31", "2026-03-31", "2026-03-31", "2026-04-30"},
		{"a moved due day before the anchor", Weekly, 1, "2026-03-09", "2026-03-04", "2026-03-01", "2026-03-16"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Recurrence{Frequency: tt.frequency, Interval: tt.interval, AnchorOn: day(tt.anchor)}
			if got := r.NextDueOn(day(tt.after), day(tt.today)); !got.Equal(day(tt.want)) {
				t.Errorf("NextDueOn = %s, want %s", got.Format(time.DateOnly), tt.want)
			}
		})
	}
}

func TestValidRecurrence(t *testing.T) {
	tests := []struct {
		frequency string
		interval  int
		want      bool
	}{
		{Daily, 1, true}, {Yearly, 99, true}, {Weekly, 0, false}, {Monthly, 100, false}, {"hourly", 1, false}, {"", 1, false},
	}
	for _, tt := range tests {
		if got := ValidRecurrence(tt.frequency, tt.interval); got != tt.want {
			t.Errorf("ValidRecurrence(%q, %d) = %v", tt.frequency, tt.interval, got)
		}
	}
}
