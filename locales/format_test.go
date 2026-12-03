package locales

import (
	"testing"
	"testing/fstest"
)

func TestCatalog_Format(t *testing.T) {
	c, err := load(fstest.MapFS{
		"en.json": {Data: []byte(`{"code": "Use {code} in {minutes, plural, =0 {no time} one {# minute} other {# minutes}}.", "plain": "Hello", "broken": "Hi {name"}`)},
		"cs.json": {Data: []byte(`{"code": "Kód {code} platí {minutes, plural, one {# minutu} few {# minuty} other {# minut}}."}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		lang, key string
		args      map[string]any
		want      string
	}{
		{"en", "code", map[string]any{"code": "ABCD-EFGH", "minutes": 10}, "Use ABCD-EFGH in 10 minutes."},
		{"en", "code", map[string]any{"code": "X", "minutes": 1}, "Use X in 1 minute."},
		{"en", "code", map[string]any{"code": "X", "minutes": 0}, "Use X in no time."},
		{"cs", "code", map[string]any{"code": "X", "minutes": 3}, "Kód X platí 3 minuty."},
		{"cs", "code", map[string]any{"code": "X", "minutes": 10}, "Kód X platí 10 minut."},
		{"cs-CZ, en;q=0.5", "code", map[string]any{"code": "X", "minutes": 1}, "Kód X platí 1 minutu."},
		{"de", "code", map[string]any{"code": "X", "minutes": 2}, "Use X in 2 minutes."}, // falls back to en
		{"en", "plain", nil, "Hello"},
		{"en", "broken", map[string]any{"name": "Ada"}, "Hi {name"},
		{"en", "code", map[string]any{"code": "X"}, "Use {code} in {minutes, plural, =0 {no time} one {# minute} other {# minutes}}."},
		{"en", "missing", nil, "missing"},
	}
	for _, tt := range tests {
		if got := c.Format(tt.lang, tt.key, tt.args); got != tt.want {
			t.Errorf("Format(%s, %s) = %q, want %q", tt.lang, tt.key, got, tt.want)
		}
	}
}

// Every message with arguments in the embedded catalogues parses.
func TestCatalog_EmbeddedMessagesParse(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for tag, msgs := range c.messages {
		for key, msg := range msgs {
			if err := checkICU(msg); err != nil {
				t.Errorf("%s %s: %v", tag, key, err)
			}
		}
	}
}
