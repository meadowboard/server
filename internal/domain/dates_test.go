package domain

import (
	"testing"
	"time"
)

func TestDatesInOrder(t *testing.T) {
	day := func(s string) *time.Time {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return &d
	}
	tests := []struct {
		name       string
		start, due *time.Time
		want       bool
	}{
		{"neither", nil, nil, true},
		{"start only", day("2027-01-10"), nil, true},
		{"due only", nil, day("2027-01-10"), true},
		{"same day", day("2027-01-10"), day("2027-01-10"), true},
		{"due after start", day("2027-01-10"), day("2027-02-01"), true},
		{"due before start", day("2027-01-10"), day("2027-01-09"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DatesInOrder(tt.start, tt.due); got != tt.want {
				t.Errorf("DatesInOrder() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestReminderDays(t *testing.T) {
	prague, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		t.Fatal(err)
	}
	day := func(s string) time.Time {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	tests := []struct {
		name             string
		now              string
		loc              *time.Location
		dueSoon, overdue string
		ok               bool
	}{
		{"before nine in the workspace", "2026-03-10T07:59:59Z", prague, "", "", false},
		{"from nine in the workspace", "2026-03-10T08:00:00Z", prague, "2026-03-11", "2026-03-09", true},
		{"late evening, still the same local day", "2026-03-10T22:59:00Z", prague, "2026-03-11", "2026-03-09", true},
		{"after local midnight, before nine", "2026-03-10T23:30:00Z", prague, "", "", false},
		{"the local day differs from UTC", "2026-03-10T23:30:00Z", time.FixedZone("UTC+14", 14*3600), "2026-03-12", "2026-03-10", true},
		{"over a month end", "2026-02-28T12:00:00Z", time.UTC, "2026-03-01", "2026-02-27", true},
		{"over a year end", "2026-12-31T12:00:00Z", time.UTC, "2027-01-01", "2026-12-30", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now, err := time.Parse(time.RFC3339, tt.now)
			if err != nil {
				t.Fatal(err)
			}
			soon, over, ok := ReminderDays(now, tt.loc)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v", ok, tt.ok)
			}
			if !ok {
				return
			}
			if !soon.Equal(day(tt.dueSoon)) || !over.Equal(day(tt.overdue)) {
				t.Errorf("got %s and %s, want %s and %s", soon.Format(time.DateOnly), over.Format(time.DateOnly), tt.dueSoon, tt.overdue)
			}
		})
	}
}
