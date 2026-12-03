// Package secrets encrypts secrets that the server stores, such as model
// provider API keys, with the deployment's secret key (MB_SECRET_KEY in
// specs/operations.md).
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
)

var b64 = base64.RawURLEncoding

// ErrUndecryptable is returned for a sealed value that this key can't
// open: it was sealed with another key, for another purpose, or changed.
var ErrUndecryptable = errors.New("secrets: the value can't be decrypted with this key")

// Key seals and opens secrets with AES-256-GCM.
type Key struct {
	aead cipher.AEAD
	id   string // identifies the key in sealed values, for rotation
}

// ParseKey reads a key: 32 bytes, base64url without padding.
func ParseKey(s string) (*Key, error) {
	raw, err := b64.DecodeString(s)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("secrets: the key must be 32 bytes, base64url without padding")
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(append([]byte("meadowboard secret key id\x00"), raw...))
	return &Key{aead: aead, id: hex.EncodeToString(sum[:4])}, nil
}

// NewKey returns a new random key in the form ParseKey reads.
func NewKey() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return b64.EncodeToString(b)
}

// Seal encrypts plaintext. purpose binds the result to where it is
// stored, such as "<workspace id>/model_provider/chat": opening it with
// another purpose fails, so a sealed value copied elsewhere is useless.
func (k *Key) Seal(plaintext, purpose string) string {
	nonce := make([]byte, k.aead.NonceSize())
	_, _ = rand.Read(nonce)
	ct := k.aead.Seal(nonce, nonce, []byte(plaintext), []byte(purpose))
	return "v1." + k.id + "." + b64.EncodeToString(ct)
}

// Open decrypts a value from Seal with the same purpose.
func (k *Key) Open(sealed, purpose string) (string, error) {
	parts := strings.Split(sealed, ".")
	if len(parts) != 3 || parts[0] != "v1" || parts[1] != k.id {
		return "", ErrUndecryptable
	}
	ct, err := b64.DecodeString(parts[2])
	if err != nil || len(ct) < k.aead.NonceSize() {
		return "", ErrUndecryptable
	}
	n := k.aead.NonceSize()
	plain, err := k.aead.Open(nil, ct[:n], ct[n:], []byte(purpose))
	if err != nil {
		return "", ErrUndecryptable
	}
	return string(plain), nil
}
