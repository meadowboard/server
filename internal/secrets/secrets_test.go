package secrets

import (
	"errors"
	"strings"
	"testing"
)

func TestKey_SealAndOpen(t *testing.T) {
	k, err := ParseKey(NewKey())
	if err != nil {
		t.Fatal(err)
	}
	sealed := k.Seal("sk-secret", "ws/model_provider/chat")
	if strings.Contains(sealed, "sk-secret") || !strings.HasPrefix(sealed, "v1.") {
		t.Fatalf("sealed = %q", sealed)
	}
	if again := k.Seal("sk-secret", "ws/model_provider/chat"); again == sealed {
		t.Fatal("sealing twice gave the same value")
	}
	if got, err := k.Open(sealed, "ws/model_provider/chat"); err != nil || got != "sk-secret" {
		t.Fatalf("Open = %q, %v", got, err)
	}

	other, _ := ParseKey(NewKey())
	// Flip one bit of the ciphertext.
	i := strings.LastIndex(sealed, ".") + 1
	raw, err := b64.DecodeString(sealed[i:])
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)/2] ^= 1
	tampered := sealed[:i] + b64.EncodeToString(raw)
	for name, open := range map[string]func() (string, error){
		"another purpose": func() (string, error) { return k.Open(sealed, "ws/model_provider/embeddings") },
		"another key":     func() (string, error) { return other.Open(sealed, "ws/model_provider/chat") },
		"changed":         func() (string, error) { return k.Open(tampered, "ws/model_provider/chat") },
		"garbage":         func() (string, error) { return k.Open("nope", "ws/model_provider/chat") },
	} {
		if _, err := open(); !errors.Is(err, ErrUndecryptable) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestParseKey_RejectsBadKeys(t *testing.T) {
	for _, s := range []string{"", "short", strings.Repeat("A", 44), NewKey() + "="} {
		if _, err := ParseKey(s); err == nil {
			t.Errorf("ParseKey(%q) accepted", s)
		}
	}
}
