package domain

import "testing"

func TestNormalizeText(t *testing.T) {
	tests := []struct{ in, want string }{
		{"  Roadmap \n", "Roadmap"},
		{"Café", "Café"}, // decomposed é becomes one code point
		{"\t", ""},
		{"a  b", "a  b"},
	}
	for _, tt := range tests {
		if got := NormalizeText(tt.in); got != tt.want {
			t.Errorf("NormalizeText(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestTextLengthBetween(t *testing.T) {
	tests := []struct {
		s      string
		lo, hi int
		want   bool
	}{
		{"", 1, 3, false},
		{"é", 1, 1, true},
		{"ééé", 1, 2, false},
		{"abc", 1, 3, true},
	}
	for _, tt := range tests {
		if got := TextLengthBetween(tt.s, tt.lo, tt.hi); got != tt.want {
			t.Errorf("TextLengthBetween(%q, %d, %d) = %v", tt.s, tt.lo, tt.hi, got)
		}
	}
}

func TestDefaultStatuses(t *testing.T) {
	got := DefaultStatuses()
	if len(got) != 5 || got[0] != (DefaultStatus{"status.backlog", "backlog", 1}) || got[4] != (DefaultStatus{"status.cancelled", "cancelled", 5}) {
		t.Fatalf("DefaultStatuses = %+v", got)
	}
}
