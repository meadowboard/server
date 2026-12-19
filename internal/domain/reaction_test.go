package domain

import (
	"strings"
	"testing"
)

func TestIsReactionEmoji(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"thumbs up", "👍", true},
		{"thumbs up with skin tone", "👍🏽", true},
		{"heart with variation selector", "❤️", true},
		{"family zwj sequence", "👨‍👩‍👧‍👦", true},
		{"flag", "🇨🇿", true},
		{"subdivision flag", "🏴\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F", true},
		{"keycap", "1️⃣", true},
		{"keycap without selector", "#⃣", true},
		{"two emoji", "🎉🎉", true},
		{"empty", "", false},
		{"text", "lol", false},
		{"emoji and text", "👍x", false},
		{"space", "👍 ", false},
		{"digit alone", "1", false},
		{"keycap with extra", "1️⃣👍", false},
		{"control", "👍\n", false},
		{"ascii symbol", "+", false},
		{"too long", strings.Repeat("👍", 17), false},
		{"invalid utf8", "\xff", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsReactionEmoji(tt.in); got != tt.want {
				t.Errorf("IsReactionEmoji(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}
