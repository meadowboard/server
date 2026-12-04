package domain

import (
	"slices"
	"testing"
)

func TestNormalizeProjectFeatures(t *testing.T) {
	tests := []struct {
		in   []string
		want []string
		ok   bool
	}{
		{[]string{}, []string{}, true},
		{[]string{"releases", "cycles"}, []string{"cycles", "releases"}, true},
		{[]string{"estimates", "releases", "cycles"}, []string{"cycles", "estimates", "releases"}, true},
		{[]string{"cycles", "cycles"}, nil, false},
		{[]string{"sprints"}, nil, false},
	}
	for _, tt := range tests {
		got, ok := NormalizeProjectFeatures(tt.in)
		if ok != tt.ok || (ok && !slices.Equal(got, tt.want)) {
			t.Errorf("NormalizeProjectFeatures(%v) = %v, %v; want %v, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}
