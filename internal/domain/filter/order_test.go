package filter

import (
	"strings"
	"testing"
)

func TestParseOrder(t *testing.T) {
	tests := []struct {
		field, direction string
		want             Order
		ok               bool
	}{
		{"", "", Order{Field: "rank"}, true},
		{"due_on", "desc", Order{Field: "due_on", Desc: true}, true},
		{"field:severity", "", Order{Field: "field:severity"}, true},
		{"field:a" + strings.Repeat("b", 31), "desc", Order{Field: "field:a" + strings.Repeat("b", 31), Desc: true}, true},
		{"field:", "", Order{}, false},
		{"field:Bad", "", Order{}, false},
		{"field:1st", "", Order{}, false},
		{"field:a" + strings.Repeat("b", 32), "", Order{}, false},
		{"title", "", Order{}, false},
		{"field:severity", "up", Order{}, false},
	}
	for _, tt := range tests {
		got, ok := ParseOrder(tt.field, tt.direction)
		if ok != tt.ok || got != tt.want {
			t.Errorf("ParseOrder(%q, %q) = %+v, %v; want %+v, %v", tt.field, tt.direction, got, ok, tt.want, tt.ok)
		}
	}
	if key, ok := (Order{Field: "field:severity"}).CustomKey(); !ok || key != "severity" {
		t.Errorf("CustomKey = %q, %v", key, ok)
	}
	if _, ok := (Order{Field: "rank"}).CustomKey(); ok {
		t.Error("rank is not a custom key")
	}
}
