package domain

import (
	"slices"
	"testing"
)

const (
	jana  = "0193a5e0-0000-7000-8000-000000000001"
	petr  = "0193a5e0-0000-7000-8000-000000000002"
	upper = "0193A5E0-0000-7000-8000-000000000002"
)

func TestMentions(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{"none", "Plain text", nil},
		{"one", "Hi [@Jana](mention:" + jana + ")!", []string{jana}},
		{"order and repeats", "[@Petr](mention:" + petr + ") and [@Jana](mention:" + jana + "), again [Petr](mention:" + upper + ")", []string{petr, jana}},
		{"link text is ignored", "[@Somebody else](mention:" + jana + ")", []string{jana}},
		{"not an id", "[@x](mention:abc) [@y](mention:" + jana + "x)", nil},
		{"other links", "[site](https://example.com/mention:" + jana + ")", nil},
		{"inside code", "`[@Jana](mention:" + jana + ")`\n\n```\n[@Jana](mention:" + jana + ")\n```", nil},
		{"reference link", "[@Jana][j]\n\n[j]: mention:" + jana, []string{jana}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Mentions(tt.in); !slices.Equal(got, tt.want) {
				t.Fatalf("Mentions(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestNewMentions(t *testing.T) {
	before := "[@Jana](mention:" + jana + ")"
	after := "[@Jana](mention:" + jana + ") [@Petr](mention:" + petr + ")"
	if got := NewMentions(before, after); !slices.Equal(got, []string{petr}) {
		t.Fatalf("NewMentions = %v, want [%s]", got, petr)
	}
	if got := NewMentions(after, before); got != nil {
		t.Fatalf("removing a mention gave %v", got)
	}
}
