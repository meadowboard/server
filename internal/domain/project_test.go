package domain

import "testing"

func TestIsProjectState(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"planned", true},
		{"active", true},
		{"paused", true},
		{"completed", true},
		{"cancelled", true},
		{"", false},
		{"Active", false},
		{"done", false},
	}
	for _, tt := range tests {
		if got := IsProjectState(tt.in); got != tt.want {
			t.Errorf("IsProjectState(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestEstimateFits(t *testing.T) {
	tests := []struct {
		scale    string
		estimate int
		want     bool
	}{
		{"points", 0, true},
		{"points", 1000, true},
		{"points", 1001, false},
		{"hours", 7, true},
		{"hours", -1, false},
		{"fibonacci", 0, true},
		{"fibonacci", 8, true},
		{"fibonacci", 89, true},
		{"fibonacci", 4, false},
		{"fibonacci", 144, false},
		{"tshirt", 1, true},
		{"tshirt", 6, true},
		{"tshirt", 0, false},
		{"tshirt", 7, false},
	}
	for _, tt := range tests {
		if got := EstimateFits(tt.scale, tt.estimate); got != tt.want {
			t.Errorf("EstimateFits(%q, %d) = %v, want %v", tt.scale, tt.estimate, got, tt.want)
		}
	}
	for _, s := range EstimateScales {
		if !IsEstimateScale(s) {
			t.Errorf("IsEstimateScale(%q) = false", s)
		}
	}
	if IsEstimateScale("days") {
		t.Error("IsEstimateScale(days) = true")
	}
}
