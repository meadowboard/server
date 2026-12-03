package domain

import "testing"

func TestNormalizeMarkdown(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"plain markdown is kept", "# Title\n\n- [ ] task\n\n| a | b |\n|---|---|\n| 1 | 2 |", "# Title\n\n- [ ] task\n\n| a | b |\n|---|---|\n| 1 | 2 |"},
		{"inline html is removed", "Hello <b>world</b>!", "Hello world!"},
		{"html block is removed", "Before\n\n<div onclick=\"x()\">\nhidden\n</div>\n\nAfter", "Before\n\n\nAfter"},
		{"script block is removed", "<script>alert(1)</script>\n\nText", "Text"},
		{"html in code is kept", "Use `<b>` for bold.\n\n```\n<div></div>\n```", "Use `<b>` for bold.\n\n```\n<div></div>\n```"},
		{"comment is removed", "a <!-- note --> b", "a  b"},
		{"text is normalised", "  Café  ", "Café"},
		{"autolinks are kept", "<https://example.com>", "<https://example.com>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NormalizeMarkdown(tt.in); got != tt.want {
				t.Fatalf("NormalizeMarkdown(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
