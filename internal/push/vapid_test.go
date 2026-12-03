package push

import (
	"crypto/ecdh"
	"crypto/rand"
	"strings"
	"testing"
)

func TestParseVAPID(t *testing.T) {
	key, err := NewPrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	v, err := ParseVAPID(key, "mailto:ops@example.org")
	if err != nil {
		t.Fatalf("ParseVAPID: %v", err)
	}
	pub, err := b64.DecodeString(v.PublicKey())
	if err != nil || len(pub) != 65 || pub[0] != 4 {
		t.Fatalf("public key = %q (%v)", v.PublicKey(), err)
	}
	for _, tt := range []struct{ name, key, subject string }{
		{"short key", key[:20], "mailto:ops@example.org"},
		{"padded key", key + "=", "mailto:ops@example.org"},
		{"zero key", strings.Repeat("A", 43), "mailto:ops@example.org"},
		{"http subject", key, "http://example.org"},
		{"no subject", key, ""},
	} {
		if _, err := ParseVAPID(tt.key, tt.subject); err == nil {
			t.Errorf("%s: accepted", tt.name)
		}
	}
	if _, err := ParseVAPID(key, "https://example.org/contact"); err != nil {
		t.Errorf("https subject: %v", err)
	}
}

func TestKeys_Validate(t *testing.T) {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p256dh := b64.EncodeToString(k.PublicKey().Bytes())
	auth := b64.EncodeToString(make([]byte, 16))
	if err := (Keys{P256DH: p256dh, Auth: auth}).Validate(); err != nil {
		t.Fatalf("valid keys: %v", err)
	}
	if err := (Keys{P256DH: p256dh + "=", Auth: auth + "=="}).Validate(); err != nil {
		t.Fatalf("padded keys: %v", err)
	}
	for name, keys := range map[string]Keys{
		"not base64":   {P256DH: "!!", Auth: auth},
		"not a point":  {P256DH: b64.EncodeToString(append([]byte{4}, make([]byte, 64)...)), Auth: auth},
		"short auth":   {P256DH: p256dh, Auth: b64.EncodeToString(make([]byte, 8))},
		"compressed":   {P256DH: b64.EncodeToString(k.PublicKey().Bytes()[:33]), Auth: auth},
		"missing auth": {P256DH: p256dh},
	} {
		if err := keys.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
