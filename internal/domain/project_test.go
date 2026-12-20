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
