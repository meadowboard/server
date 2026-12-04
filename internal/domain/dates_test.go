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
