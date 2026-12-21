package locales

import (
	"strings"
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

func TestCatalog_InvitationEmail(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"inviter": "Ada", "workspace": "acme", "url": "https://acme.example.com/sign-in", "days": 14}
	want := "Ada invited you to join acme. Sign in with this email address to accept: https://acme.example.com/sign-in\n\nThe invitation expires in 14 days."
	if got := c.Format("en", "email.invitation.body", args); got != want {
		t.Fatalf("body = %q", got)
	}
}

func TestCatalog_Locale(t *testing.T) {
	c, err := load(fstest.MapFS{"en.json": {Data: []byte(`{}`)}, "cs.json": {Data: []byte(`{}`)}})
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{"cs-CZ, en;q=0.5": "cs", "de, en;q=0.5": "en", "": "en", "not a language": "en"} {
		if got := c.Locale(in); got != want {
			t.Errorf("Locale(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCatalog_EmailArgumentsAreSupported(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	// Every email message must format with this formatter's subset of
	// ICU, so a message using an unsupported type is caught here.
	args := map[string]any{"inviter": "Ada", "workspace": "acme", "url": "u", "days": 1, "code": "ABCD-EFGH", "minutes": 10,
		"count": 2, "more": 1, "lines": "l", "inbox": "i", "preferences": "p", "title": "t", "reason": "r"}
	for tag, msgs := range c.messages {
		for key, msg := range msgs {
			if len(key) < 6 || key[:6] != "email." {
				continue
			}
			if _, err := formatICU(msg, tag, args); err != nil {
				t.Errorf("%s %s: %v", tag, key, err)
			}
		}
	}
}

func TestCatalog_NotificationEmail(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"workspace": "acme", "count": 1, "more": 0, "lines": "WEB-1 Fix it: Assigned to you\nhttps://acme.example.com/projects/WEB/items/1",
		"inbox": "https://acme.example.com/inbox", "preferences": "https://acme.example.com/preferences"}
	if got := c.Format("en", "email.notifications.subject", args); got != "1 new notification in acme" {
		t.Fatalf("subject = %q", got)
	}
	want := "Here is what is waiting for you in acme:\n\nWEB-1 Fix it: Assigned to you\nhttps://acme.example.com/projects/WEB/items/1\n\n" +
		"Open your inbox: https://acme.example.com/inbox\nChoose which notifications are emailed: https://acme.example.com/preferences"
	if got := c.Format("en", "email.notifications.body", args); got != want {
		t.Fatalf("body = %q", got)
	}
	args["more"] = 3
	if got := c.Format("en", "email.notifications.body", args); !strings.Contains(got, "\n\nAnd 3 more in your inbox.\n\nOpen your inbox") {
		t.Fatalf("body with more = %q", got)
	}
}
