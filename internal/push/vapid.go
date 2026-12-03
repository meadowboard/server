// Package push sends Web Push notifications (RFC 8030) signed with the
// deployment's VAPID key (RFC 8292) and encrypted for the device
// (RFC 8291). See specs/notifications.md, Push delivery.
package push

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
)

// VAPID is the deployment's application server identity.
type VAPID struct {
	key     *ecdsa.PrivateKey
	public  []byte // uncompressed point
	Subject string // mailto: or https: contact
}

var b64 = base64.RawURLEncoding

// ParseVAPID reads a private key (32 bytes, base64url without padding)
// and the contact subject, as in MB_VAPID_PRIVATE_KEY and
// MB_VAPID_SUBJECT.
func ParseVAPID(privateKey, subject string) (*VAPID, error) {
	raw, err := b64.DecodeString(privateKey)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("push: the VAPID private key must be 32 bytes, base64url without padding")
	}
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return nil, fmt.Errorf("push: invalid VAPID private key: %w", err)
	}
	public, err := key.PublicKey.Bytes()
	if err != nil {
		return nil, fmt.Errorf("push: invalid VAPID private key: %w", err)
	}
	u, err := url.Parse(subject)
	if err != nil || (u.Scheme != "mailto" && u.Scheme != "https") || (u.Opaque == "" && u.Host == "") {
		return nil, errors.New("push: the VAPID subject must be a mailto: or https: URL")
	}
	return &VAPID{key: key, public: public, Subject: subject}, nil
}

// PublicKey returns the public key as PushManager.subscribe expects it:
// the uncompressed point, base64url without padding.
func (v *VAPID) PublicKey() string { return b64.EncodeToString(v.public) }

// NewPrivateKey generates a VAPID private key in the form ParseVAPID
// reads.
func NewPrivateKey() (string, error) {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	return b64.EncodeToString(k.Bytes()), nil
}

// Subscription keys, as a browser's PushSubscription.toJSON() gives them.
type Keys struct {
	P256DH string `json:"p256dh"`
	Auth   string `json:"auth"`
}

// ErrInvalidKeys is returned for keys that are not a P-256 public key and
// a 16-byte authentication secret.
var ErrInvalidKeys = errors.New("push: invalid subscription keys")

// decodeB64 accepts base64url with or without padding.
func decodeB64(s string) ([]byte, error) {
	if b, err := b64.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.URLEncoding.DecodeString(s)
}

// Validate checks the keys of a subscription.
func (k Keys) Validate() error {
	_, _, err := k.decode()
	return err
}

func (k Keys) decode() (*ecdh.PublicKey, []byte, error) {
	p, err := decodeB64(k.P256DH)
	if err != nil {
		return nil, nil, ErrInvalidKeys
	}
	pub, err := ecdh.P256().NewPublicKey(p)
	if err != nil || len(p) != 65 {
		return nil, nil, ErrInvalidKeys
	}
	auth, err := decodeB64(k.Auth)
	if err != nil || len(auth) != 16 {
		return nil, nil, ErrInvalidKeys
	}
	return pub, auth, nil
}
