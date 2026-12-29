package domain

import (
	"testing"
	"time"
)

func TestTimerMinutes(t *testing.T) {
	start := time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		ran  time.Duration
		want int
		ok   bool
	}{
		{"stopped at once", 0, 1, true},
		{"clock went back", -time.Second, 1, true},
		{"under half a minute", 20 * time.Second, 1, true},
		{"rounds down", 5*time.Minute + 29*time.Second, 5, true},
		{"rounds up", 5*time.Minute + 30*time.Second, 6, true},
		{"a whole day", 24 * time.Hour, 1440, true},
		{"more than a day", 24*time.Hour + time.Second, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, ok := TimerMinutes(start, start.Add(tt.ran)); got != tt.want || ok != tt.ok {
				t.Fatalf("TimerMinutes(%v) = %d, %v; want %d, %v", tt.ran, got, ok, tt.want, tt.ok)
			}
		})
	}
}
