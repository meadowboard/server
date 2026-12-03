package push

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func newTestVAPID(t *testing.T) *VAPID {
	t.Helper()
	key, err := NewPrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	v, err := ParseVAPID(key, "mailto:ops@example.org")
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// checkVAPID verifies the Authorization header like a push service.
func checkVAPID(t *testing.T, header, publicKey, audience string, now time.Time) {
	t.Helper()
	rest, ok := strings.CutPrefix(header, "vapid t=")
	jwt, k, ok2 := strings.Cut(rest, ", k=")
	if !ok || !ok2 || k != publicKey {
		t.Fatalf("Authorization = %q", header)
	}
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt = %q", jwt)
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), mustB64(t, k))
	if err != nil {
		t.Fatal(err)
	}
	sig := mustB64(t, parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("the VAPID signature doesn't verify")
	}
	var claims struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(mustB64(t, parts[1]), &claims); err != nil {
		t.Fatal(err)
	}
	if claims.Aud != audience || claims.Sub != "mailto:ops@example.org" || claims.Exp != now.Add(12*time.Hour).Unix() {
		t.Fatalf("claims = %+v", claims)
	}
}

func TestSender_SendsAnEncryptedSignedMessage(t *testing.T) {
	now := time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)
	vapid := newTestVAPID(t)
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)

	var got *http.Request
	var body []byte
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	s := &Sender{VAPID: vapid, Client: srv.Client(), Now: func() time.Time { return now }}
	res, err := s.Send(t.Context(), Message{Endpoint: srv.URL + "/send/abc", Keys: Keys{P256DH: b64.EncodeToString(ua.PublicKey().Bytes()), Auth: b64.EncodeToString(auth)},
		Payload: []byte(`{"title":"hi"}`), TTL: time.Hour, Urgency: "high", Topic: TopicFor("item")})
	if res != Sent || err != nil {
		t.Fatalf("Send = %v, %v", res, err)
	}
	if got.URL.Path != "/send/abc" || got.Header.Get("Content-Encoding") != "aes128gcm" || got.Header.Get("TTL") != "3600" ||
		got.Header.Get("Urgency") != "high" || got.Header.Get("Topic") != TopicFor("item") || len(TopicFor("item")) != 32 {
		t.Fatalf("request = %s %v", got.URL, got.Header)
	}
	checkVAPID(t, got.Header.Get("Authorization"), vapid.PublicKey(), srv.URL, now)

	// The device can read it.
	salt, idlen := body[:16], int(body[20])
	asPublic, err := ecdh.P256().NewPublicKey(body[21 : 21+idlen])
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := ua.ECDH(asPublic)
	cek, nonce, _ := deriveKeys(secret, auth, ua.PublicKey().Bytes(), asPublic.Bytes(), salt)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	if plain, err := gcm.Open(nil, nonce, body[21+idlen:], nil); err != nil || string(plain) != "{\"title\":\"hi\"}\x02" {
		t.Fatalf("decrypted %q, %v", plain, err)
	}
}

func TestSender_Results(t *testing.T) {
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	keys := Keys{P256DH: b64.EncodeToString(ua.PublicKey().Bytes()), Auth: b64.EncodeToString(make([]byte, 16))}
	tests := []struct {
		status int
		want   Result
	}{
		{http.StatusCreated, Sent},
		{http.StatusNotFound, Gone},
		{http.StatusGone, Gone},
		{http.StatusTooManyRequests, Retry},
		{http.StatusServiceUnavailable, Retry},
		{http.StatusBadRequest, Rejected},
		{http.StatusRequestEntityTooLarge, Rejected},
		{http.StatusFound, Rejected},
	}
	for _, tt := range tests {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "https://elsewhere.example.org/")
			w.WriteHeader(tt.status)
		}))
		s := &Sender{VAPID: newTestVAPID(t), Client: srv.Client(), Now: time.Now}
		c := *srv.Client()
		c.CheckRedirect = NewClient().CheckRedirect
		s.Client = &c
		if res, _ := s.Send(t.Context(), Message{Endpoint: srv.URL, Keys: keys, Payload: []byte("x")}); res != tt.want {
			t.Errorf("status %d: result %v, want %v", tt.status, res, tt.want)
		}
		srv.Close()
	}
	s := &Sender{VAPID: newTestVAPID(t), Now: time.Now}
	if res, _ := s.Send(t.Context(), Message{Endpoint: "https://push.example.org/", Keys: Keys{P256DH: "x", Auth: "y"}, Payload: []byte("x")}); res != Rejected {
		t.Errorf("bad keys: %v", res)
	}
}

// The default client never connects into the server's own network.
func TestNewClient_RefusesPrivateAddresses(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusCreated) }))
	defer srv.Close()
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	keys := Keys{P256DH: b64.EncodeToString(ua.PublicKey().Bytes()), Auth: b64.EncodeToString(make([]byte, 16))}
	s := &Sender{VAPID: newTestVAPID(t), Now: time.Now}
	if res, err := s.Send(t.Context(), Message{Endpoint: srv.URL, Keys: keys, Payload: []byte("x")}); res != Rejected || err == nil {
		t.Fatalf("Send to %s = %v, %v", srv.URL, res, err)
	}
	for addr, want := range map[string]bool{
		"127.0.0.1": false, "10.1.2.3": false, "192.168.0.1": false, "169.254.169.254": false, "100.64.0.1": false,
		"::1": false, "fd00::1": false, "fe80::1": false, "::ffff:127.0.0.1": false, "0.0.0.0": false,
		"203.0.113.9": true, "2001:db8::1": true, "8.8.8.8": true,
	} {
		if got := publicAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("publicAddr(%s) = %v, want %v", addr, got, want)
		}
	}
}
