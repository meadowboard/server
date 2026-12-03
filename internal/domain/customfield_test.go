package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestManifestCustomFields(t *testing.T) {
	fields, err := ManifestCustomFields(json.RawMessage(`{"id": "x", "custom_fields": [
		{"key": "path", "type": "string", "label_key": "a"},
		{"key": "tier", "type": "enum", "label_key": "b", "options": [{"value": "gold", "label_key": "c"}, {"value": "silver", "label_key": "d"}]}
	]}`))
	if err != nil || len(fields) != 2 || fields[1].Key != "tier" || len(fields[1].Options) != 2 || fields[1].Options[0] != "gold" {
		t.Fatalf("fields = %+v, err %v", fields, err)
	}
	if fields, err := ManifestCustomFields(json.RawMessage(`{"id": "x"}`)); err != nil || len(fields) != 0 {
		t.Fatalf("no fields = %+v, err %v", fields, err)
	}
}

func TestValidCustomFieldValue(t *testing.T) {
	tests := []struct {
		typ   string
		value string
		want  bool
	}{
		{"string", `"hello"`, true},
		{"string", `"` + strings.Repeat("é", 2000) + `"`, true},
		{"string", `"` + strings.Repeat("a", 2001) + `"`, false},
		{"string", `3`, false},
		{"number", `3.5`, true},
		{"number", `-1e300`, true},
		{"number", `"3"`, false},
		{"boolean", `true`, true},
		{"boolean", `"true"`, false},
		{"date", `"2027-02-28"`, true},
		{"date", `"2027-02-30"`, false},
		{"date", `"2027-2-3"`, false},
		{"date", `"2027-02-28T00:00:00Z"`, false},
		{"url", `"https://example.com/a"`, true},
		{"url", `"http://example.com/a"`, false},
		{"url", `"https://u:p@example.com/a"`, false},
		{"url", `"https://example.com/` + strings.Repeat("a", 2048) + `"`, false},
		{"enum", `"gold"`, true},
		{"enum", `"bronze"`, false},
		{"unknown", `"x"`, false},
	}
	for _, tt := range tests {
		f := CustomField{Key: "k", Type: tt.typ, Options: []string{"gold", "silver"}}
		if got := f.ValidCustomFieldValue(json.RawMessage(tt.value)); got != tt.want {
			t.Errorf("%s %s = %v, want %v", tt.typ, tt.value[:min(len(tt.value), 40)], got, tt.want)
		}
	}
}
