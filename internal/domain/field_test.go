package domain

import "testing"

func TestValidFieldKey(t *testing.T) {
	for _, tc := range []struct {
		key  string
		want bool
	}{
		{"severity", true},
		{"a", true},
		{"customer_tier_2", true},
		{"a234567890123456789012345678901b", true},
		{"a2345678901234567890123456789012c", false},
		{"", false},
		{"2fast", false},
		{"_x", false},
		{"Severity", false},
		{"sev-level", false},
	} {
		if got := ValidFieldKey(tc.key); got != tc.want {
			t.Errorf("ValidFieldKey(%q) = %v", tc.key, got)
		}
	}
}

func TestInvalidFieldOption(t *testing.T) {
	for _, tc := range []struct {
		name       string
		ids, names []string
		want       int
	}{
		{"none", nil, nil, -1},
		{"valid", []string{"a", "b"}, []string{"Low", "High"}, -1},
		{"repeated id", []string{"a", "a"}, []string{"Low", "High"}, 1},
		{"repeated name", []string{"a", "b"}, []string{"Low", " low "}, 1},
		{"empty name", []string{"a", "b"}, []string{"Low", "  "}, 1},
		{"long name", []string{"a"}, []string{"123456789012345678901234567890123456789012345678901"}, 0},
	} {
		if got := InvalidFieldOption(tc.ids, tc.names); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}
}
