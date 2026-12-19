package domain

import (
	"testing"
	"time"
)

func TestParseClock(t *testing.T) {
	tests := []struct {
		in   string
		want int
		ok   bool
	}{
		{"00:00", 0, true},
		{"07:30", 450, true},
		{"23:59", 1439, true},
		{"24:00", 0, false},
		{"7:30", 0, false},
		{"07:60", 0, false},
		{"07-30", 0, false},
		{"", 0, false},
		{"ab:cd", 0, false},
		{" 7:30", 0, false},
		{"+7:30", 0, false},
	}
	for _, tt := range tests {
		got, err := ParseClock(tt.in)
		if (err == nil) != tt.ok || (tt.ok && got != tt.want) {
			t.Errorf("ParseClock(%q) = %d, %v; want %d, ok %v", tt.in, got, err, tt.want, tt.ok)
		}
	}
}

func TestQuietHoursContains(t *testing.T) {
	prague, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		t.Fatal(err)
	}
	// 2026-12-19 is in winter time, UTC+1.
	at := func(hhmm string) time.Time {
		parsed, err := time.ParseInLocation("2006-01-02 15:04", "2026-12-19 "+hhmm, prague)
		if err != nil {
			t.Fatal(err)
		}
		return parsed.UTC()
	}
	overnight := QuietHours{Start: "22:00", End: "07:00", TimeZone: prague}
	daytime := QuietHours{Start: "12:00", End: "13:30", TimeZone: prague}
	tests := []struct {
		name  string
		hours QuietHours
		at    time.Time
		want  bool
	}{
		{"overnight, late evening", overnight, at("23:15"), true},
		{"overnight, at the start", overnight, at("22:00"), true},
		{"overnight, after midnight", overnight, at("03:00"), true},
		{"overnight, at the end", overnight, at("07:00"), false},
		{"overnight, midday", overnight, at("12:00"), false},
		{"daytime, inside", daytime, at("12:45"), true},
		{"daytime, before", daytime, at("11:59"), false},
		{"daytime, at the end", daytime, at("13:30"), false},
		{"read in its own time zone, not UTC", QuietHours{Start: "00:00", End: "01:00", TimeZone: prague}, time.Date(2026, 12, 18, 23, 30, 0, 0, time.UTC), true},
		{"empty when start equals end", QuietHours{Start: "08:00", End: "08:00", TimeZone: prague}, at("08:00"), false},
		{"no time zone", QuietHours{Start: "00:00", End: "23:59"}, at("12:00"), false},
		{"bad time", QuietHours{Start: "8", End: "09:00", TimeZone: prague}, at("08:30"), false},
	}
	for _, tt := range tests {
		if got := tt.hours.Contains(tt.at); got != tt.want {
			t.Errorf("%s: Contains = %v, want %v", tt.name, got, tt.want)
		}
	}
}
