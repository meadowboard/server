package push

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/rand"
	"strings"
	"testing"
)

func mustB64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := b64.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestEncrypt_RFC8291Example checks against the example in RFC 8291,
// Appendix A.
func TestEncrypt_RFC8291Example(t *testing.T) {
	asPrivate, err := ecdh.P256().NewPrivateKey(mustB64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	keys := Keys{P256DH: "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", Auth: "BTBZMqHH6r4Tts7J_aSIgg"}
	uaPublic, auth, err := keys.decode()
	if err != nil {
		t.Fatal(err)
	}
	salt := mustB64(t, "DGv6ra1nlYgDCS1FRnbzlw")
	secret, _ := asPrivate.ECDH(uaPublic)
	if got := b64.EncodeToString(secret); got != "kyrL1jIIOHEzg3sM2ZWRHDRB62YACZhhSlknJ672kSs" {
		t.Fatalf("ecdh_secret = %s", got)
	}
	cek, nonce, err := deriveKeys(secret, auth, uaPublic.Bytes(), asPrivate.PublicKey().Bytes(), salt)
	if err != nil || b64.EncodeToString(cek) != "oIhVW04MRdy2XN9CiKLxTg" || b64.EncodeToString(nonce) != "4h_95klXJ5E_qnoN" {
		t.Fatalf("CEK %s, NONCE %s, %v", b64.EncodeToString(cek), b64.EncodeToString(nonce), err)
	}
	body, err := encryptWith(uaPublic, auth, asPrivate, salt, mustB64(t, "V2hlbiBJIGdyb3cgdXAsIEkgd2FudCB0byBiZSBhIHdhdGVybWVsb24"))
	if err != nil {
		t.Fatal(err)
	}
	const header = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8"
	if !bytes.Equal(body[:86], mustB64(t, header)) {
		t.Fatalf("header = %s", b64.EncodeToString(body[:86]))
	}
	ct := b64.EncodeToString(body[86:])
	if !strings.HasPrefix(ct, "8pfeW0Kb") || !strings.HasSuffix(ct, "bI_0LpXMuGvnzQ") {
		t.Fatalf("ciphertext = %s", ct)
	}
}

// TestEncrypt_TheDeviceCanDecrypt decrypts a message the way a browser
// does, from its own private key.
func TestEncrypt_TheDeviceCanDecrypt(t *testing.T) {
	ua, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	keys := Keys{P256DH: b64.EncodeToString(ua.PublicKey().Bytes()), Auth: b64.EncodeToString(auth)}
	msg := []byte(`{"notification_id":"x"}`)
	body, err := Encrypt(keys, msg)
	if err != nil {
		t.Fatal(err)
	}
	salt, idlen := body[:16], int(body[20])
	asPublic, err := ecdh.P256().NewPublicKey(body[21 : 21+idlen])
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := ua.ECDH(asPublic)
	cek, nonce, _ := deriveKeys(secret, auth, ua.PublicKey().Bytes(), asPublic.Bytes(), salt)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, body[21+idlen:], nil)
	if err != nil || !bytes.Equal(plain, append(msg, 2)) {
		t.Fatalf("decrypted %q, %v", plain, err)
	}
	if _, err := Encrypt(keys, make([]byte, MaxPayload+1)); err == nil {
		t.Fatal("an oversized message was accepted")
	}
}
