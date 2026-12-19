package domain

import (
	"unicode"
	"unicode/utf8"
)

// MaxReactionEmojiBytes is the longest reaction emoji accepted, in UTF-8
// bytes. It fits the longest emoji ZWJ sequences, such as families with
// skin tones.
const MaxReactionEmojiBytes = 64

// IsReactionEmoji reports whether s is one emoji, possibly a sequence:
// pictographs with variation selectors, skin-tone modifiers and zero
// width joiners, flags of regional indicators or tags, and keycaps.
// Plain text, spaces and control characters are rejected.
func IsReactionEmoji(s string) bool {
	if s == "" || len(s) > MaxReactionEmojiBytes || !utf8.ValidString(s) {
		return false
	}
	pictographs, keycapBase := 0, false
	for _, r := range s {
		switch {
		case unicode.Is(unicode.So, r) && r > 0x7f:
			pictographs++
		case r == '#' || r == '*' || (r >= '0' && r <= '9'):
			keycapBase = true
		case r == 0x200d, r == 0xfe0e, r == 0xfe0f, r == 0x20e3:
			// zero width joiner, variation selectors, combining keycap
		case r >= 0x1f3fb && r <= 0x1f3ff:
			// skin-tone modifiers
		case r >= 0xe0020 && r <= 0xe007f:
			// tag sequences of subdivision flags
		default:
			return false
		}
	}
	if keycapBase {
		// A keycap is a digit, # or * followed by an optional variation
		// selector and the combining keycap, and nothing else.
		runes := []rune(s)
		return pictographs == 0 && runes[len(runes)-1] == 0x20e3 && (len(runes) == 2 || (len(runes) == 3 && runes[1] == 0xfe0f))
	}
	return pictographs > 0
}
