package domain

import (
	"encoding/json"
	"testing"
)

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

func TestValidFieldValue(t *testing.T) {
	opts := []string{"a", "b"}
	for _, tc := range []struct {
		fieldType, value string
		want             bool
	}{
		{"text", `"hello"`, true},
		{"text", `3`, false},
		{"number", `3.5`, true},
		{"number", `"3"`, false},
		{"date", `"2026-12-06"`, true},
		{"date", `"2026-13-01"`, false},
		{"checkbox", `true`, true},
		{"checkbox", `"yes"`, false},
		{"url", `"https://example.com/x"`, true},
		{"url", `"http://example.com"`, false},
		{"select", `"a"`, true},
		{"select", `"c"`, false},
		{"select", `["a"]`, false},
		{"multi_select", `["a", "b"]`, true},
		{"multi_select", `[]`, false},
		{"multi_select", `["a", "a"]`, false},
		{"multi_select", `["c"]`, false},
		{"multi_select", `"a"`, false},
		{"actor", `"0193a5e0-0000-7000-8000-000000000001"`, true},
		{"actor", `"someone"`, false},
		{"unknown", `"x"`, false},
	} {
		if got := ValidFieldValue(tc.fieldType, opts, json.RawMessage(tc.value)); got != tc.want {
			t.Errorf("%s %s: got %v", tc.fieldType, tc.value, got)
		}
	}
}
