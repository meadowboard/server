package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"
)

func TestVerifierMatches(t *testing.T) {
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if challenge != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Fatalf("challenge = %s", challenge) // RFC 7636, appendix B
	}
	for v, want := range map[string]bool{
		verifier:                  true,
		verifier[:42]:             false,
		strings.Repeat("a", 129):  false,
		verifier[:42] + "!":       false,
		strings.ToUpper(verifier): false,
	} {
		if got := verifierMatches(v, challenge); got != want {
			t.Errorf("verifierMatches(%q) = %v", v, got)
		}
	}
}
