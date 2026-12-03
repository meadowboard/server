package push

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
)

// recordSize is the aes128gcm record size (RFC 8188). A push message is a
// single record, so it only needs to be larger than the message.
const recordSize = 4096

// uncompressedP256Len is the length of an uncompressed P-256 point.
const uncompressedP256Len = 65

// MaxPayload is the largest plaintext a single record can carry: the
// record size minus the AES-GCM tag and the padding delimiter.
const MaxPayload = recordSize - 16 - 1

// Encrypt encrypts a message for a subscription with the aes128gcm content
// coding, as RFC 8291 describes for Web Push.
func Encrypt(keys Keys, plaintext []byte) ([]byte, error) {
	return encrypt(keys, plaintext, rand.Reader)
}

func encrypt(keys Keys, plaintext []byte, random io.Reader) ([]byte, error) {
	if len(plaintext) > MaxPayload {
		return nil, errTooLarge
	}
	uaPublic, authSecret, err := keys.decode()
	if err != nil {
		return nil, err
	}
	asPrivate, err := ecdh.P256().GenerateKey(random)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := io.ReadFull(random, salt); err != nil {
		return nil, err
	}
	return encryptWith(uaPublic, authSecret, asPrivate, salt, plaintext)
}

func encryptWith(uaPublic *ecdh.PublicKey, authSecret []byte, asPrivate *ecdh.PrivateKey, salt, plaintext []byte) ([]byte, error) {
	ecdhSecret, err := asPrivate.ECDH(uaPublic)
	if err != nil {
		return nil, err
	}
	asPublic := asPrivate.PublicKey().Bytes()
	cek, nonce, err := deriveKeys(ecdhSecret, authSecret, uaPublic.Bytes(), asPublic, salt)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(asPublic) != uncompressedP256Len {
		return nil, errors.New("push: unexpected public key length")
	}
	// The last (and only) record ends with the delimiter 0x02.
	record := append(append([]byte{}, plaintext...), 2)
	header := make([]byte, 0, 16+4+1+len(asPublic))
	header = append(header, salt...)
	header = binary.BigEndian.AppendUint32(header, recordSize)
	header = append(header, uncompressedP256Len) // idlen: the key id is the public key
	header = append(header, asPublic...)
	return gcm.Seal(header, nonce, record, nil), nil
}

// deriveKeys returns the content encryption key and nonce of RFC 8291,
// section 3.4, and RFC 8188, section 2.2.
func deriveKeys(ecdhSecret, authSecret, uaPublic, asPublic, salt []byte) (cek, nonce []byte, err error) {
	keyInfo := append(append([]byte("WebPush: info\x00"), uaPublic...), asPublic...)
	prkKey, err := hkdf.Extract(sha256.New, ecdhSecret, authSecret)
	if err != nil {
		return nil, nil, err
	}
	ikm, err := hkdf.Expand(sha256.New, prkKey, string(keyInfo), 32)
	if err != nil {
		return nil, nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, nil, err
	}
	if cek, err = hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16); err != nil {
		return nil, nil, err
	}
	nonce, err = hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	return cek, nonce, err
}
