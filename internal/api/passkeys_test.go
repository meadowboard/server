package api

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"

	"github.com/meadowboard/server/internal/store"
)

// The fake's passkey data, kept apart from the email-code data.
var (
	fakeHandles    = map[*fakeAccounts]map[string][]byte{}
	fakePasskeys   = map[*fakeAccounts][]store.Passkey{}
	fakeChallenges = map[*fakeAccounts]map[string]*fakeChallenge{}
)

type fakeChallenge struct {
	store.AuthChallenge
	used bool
}

func (f *fakeAccounts) GetAccount(_ context.Context, id string) (store.Account, error) {
	for _, a := range f.accounts {
		if a.ID == id {
			return a, nil
		}
	}
	return store.Account{}, store.ErrNotFound
}

func (f *fakeAccounts) WebAuthnUserHandle(_ context.Context, accountID string, handle []byte) ([]byte, error) {
	if fakeHandles[f] == nil {
		fakeHandles[f] = map[string][]byte{}
	}
	if h, ok := fakeHandles[f][accountID]; ok {
		return h, nil
	}
	fakeHandles[f][accountID] = handle
	return handle, nil
}

func (f *fakeAccounts) GetAccountByWebAuthnHandle(ctx context.Context, handle []byte) (store.Account, error) {
	for id, h := range fakeHandles[f] {
		if bytes.Equal(h, handle) {
			return f.GetAccount(ctx, id)
		}
	}
	return store.Account{}, store.ErrNotFound
}

func (f *fakeAccounts) SaveAuthChallenge(_ context.Context, c store.AuthChallenge) error {
	if fakeChallenges[f] == nil {
		fakeChallenges[f] = map[string]*fakeChallenge{}
	}
	fakeChallenges[f][c.ID] = &fakeChallenge{AuthChallenge: c}
	return nil
}

func (f *fakeAccounts) UseAuthChallenge(_ context.Context, id, kind, ws string, now time.Time) (store.AuthChallenge, error) {
	c, ok := fakeChallenges[f][id]
	if !ok || c.used || c.Kind != kind || c.WorkspaceID != ws || !now.Before(c.ExpiresAt) {
		return store.AuthChallenge{}, store.ErrNotFound
	}
	c.used = true
	return c.AuthChallenge, nil
}

func (f *fakeAccounts) ListPasskeys(_ context.Context, accountID string) ([]store.Passkey, error) {
	var out []store.Passkey
	for _, p := range fakePasskeys[f] {
		if p.AccountID == accountID {
			out = append(out, p)
		}
	}
	return out, nil
}

func (f *fakeAccounts) AddPasskey(_ context.Context, p store.Passkey, _, _, _ string) error {
	for _, old := range fakePasskeys[f] {
		if bytes.Equal(old.CredentialID, p.CredentialID) {
			return store.ErrDuplicate
		}
	}
	fakePasskeys[f] = append(fakePasskeys[f], p)
	return nil
}

func (f *fakeAccounts) UsePasskey(_ context.Context, id string, count uint32, record []byte, at time.Time) error {
	for i, p := range fakePasskeys[f] {
		if p.ID == id {
			fakePasskeys[f][i].SignCount, fakePasskeys[f][i].Record, fakePasskeys[f][i].LastUsedAt = count, record, &at
		}
	}
	return nil
}

func (f *fakeAccounts) RemovePasskey(_ context.Context, accountID, id, _, _, _ string, _ time.Time) error {
	for i, p := range fakePasskeys[f] {
		if p.ID == id && p.AccountID == accountID {
			fakePasskeys[f] = slices.Delete(fakePasskeys[f], i, i+1)
			return nil
		}
	}
	return store.ErrNotFound
}

// authenticator is a software passkey: an ES256 key that answers WebAuthn
// ceremonies the way a platform authenticator does.
type authenticator struct {
	key    *ecdsa.PrivateKey
	credID []byte
	handle []byte // learned at registration
	count  uint32
	origin string
	rpID   string
}

func newAuthenticator(t *testing.T) *authenticator {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &authenticator{key: key, credID: id, origin: "https://example.com", rpID: "example.com"}
}

const (
	flagUP = 0x01
	flagUV = 0x04
	flagAT = 0x40
)

func b64u(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (a *authenticator) authData(t *testing.T, flags byte, attested bool) []byte {
	t.Helper()
	h := sha256.Sum256([]byte(a.rpID))
	out := append(h[:], flags)
	out = binary.BigEndian.AppendUint32(out, a.count)
	if attested {
		pub, err := a.key.PublicKey.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		cose, err := webauthncbor.Marshal(webauthncose.EC2PublicKeyData{
			PublicKeyData: webauthncose.PublicKeyData{KeyType: int64(webauthncose.EllipticKey), Algorithm: int64(webauthncose.AlgES256)},
			Curve:         1, XCoord: pub[1:33], YCoord: pub[33:65]})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, make([]byte, 16)...)
		out = append(out, 0, 16) // the credential id length; newAuthenticator makes 16-byte ids
		out = append(out, a.credID...)
		out = append(out, cose...)
	}
	return out
}

func (a *authenticator) clientData(kind, challenge string) []byte {
	b, _ := json.Marshal(map[string]any{"type": kind, "challenge": challenge, "origin": a.origin, "crossOrigin": false})
	return b
}

// webAuthnChallenge reads a challenge answer.
type challengeAnswer struct {
	ChallengeID string `json:"challenge_id"`
	Options     struct {
		Challenge string `json:"challenge"`
		RPID      string `json:"rpId"`
		RP        struct {
			ID string `json:"id"`
		} `json:"rp"`
		User struct {
			ID string `json:"id"`
		} `json:"user"`
		AuthenticatorSelection struct {
			ResidentKey      string `json:"residentKey"`
			UserVerification string `json:"userVerification"`
		} `json:"authenticatorSelection"`
		UserVerification   string            `json:"userVerification"`
		ExcludeCredentials []json.RawMessage `json:"excludeCredentials"`
		AllowCredentials   []json.RawMessage `json:"allowCredentials"`
	} `json:"options"`
}

func readChallenge(t *testing.T, body []byte) challengeAnswer {
	t.Helper()
	var c challengeAnswer
	if err := json.Unmarshal(body, &c); err != nil || c.ChallengeID == "" || c.Options.Challenge == "" {
		t.Fatalf("challenge = %s", body)
	}
	return c
}

// register answers a creation challenge.
func (a *authenticator) register(t *testing.T, c challengeAnswer, flags byte) string {
	t.Helper()
	handle, err := base64.RawURLEncoding.DecodeString(c.Options.User.ID)
	if err != nil {
		t.Fatalf("user id %q: %v", c.Options.User.ID, err)
	}
	a.handle = handle
	att, err := webauthncbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": a.authData(t, flags, true)})
	if err != nil {
		t.Fatal(err)
	}
	cred, _ := json.Marshal(map[string]any{"id": b64u(a.credID), "rawId": b64u(a.credID), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64u(a.clientData("webauthn.create", c.Options.Challenge)),
			"attestationObject": b64u(att), "transports": []string{"internal"}},
		"authenticatorAttachment": "platform", "clientExtensionResults": map[string]any{}})
	return string(cred)
}

// assert answers a request challenge; it counts the use first unless
// replay is set.
func (a *authenticator) assert(t *testing.T, challenge string, flags byte, replay bool) string {
	t.Helper()
	if !replay {
		a.count++
	}
	cd := a.clientData("webauthn.get", challenge)
	ad := a.authData(t, flags, false)
	h := sha256.Sum256(cd)
	digest := sha256.Sum256(append(slices.Clone(ad), h[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	cred, _ := json.Marshal(map[string]any{"id": b64u(a.credID), "rawId": b64u(a.credID), "type": "public-key",
		"response":                map[string]any{"clientDataJSON": b64u(cd), "authenticatorData": b64u(ad), "signature": b64u(sig), "userHandle": b64u(a.handle)},
		"authenticatorAttachment": "platform", "clientExtensionResults": map[string]any{}})
	return string(cred)
}

const origin = "https://example.com"

// addPasskeyFor registers the authenticator for the session.
func (e *signInEnv) addPasskeyFor(t *testing.T, cookie string, a *authenticator, name string, flags byte) *httptest.ResponseRecorder {
	t.Helper()
	rec := e.do(http.MethodPost, "/v1/me/passkeys/options", "", cookie, origin)
	if rec.Code != http.StatusOK {
		t.Fatalf("options = %d %s", rec.Code, rec.Body)
	}
	c := readChallenge(t, rec.Body.Bytes())
	body, _ := json.Marshal(map[string]any{"challenge_id": c.ChallengeID, "credential": json.RawMessage(a.register(t, c, flags)), "name": name})
	return e.do(http.MethodPost, "/v1/me/passkeys", string(body), cookie, origin)
}

// passkeySignIn signs in with the authenticator and returns the response.
func (e *signInEnv) passkeySignIn(t *testing.T, a *authenticator, flags byte, replay bool) *httptest.ResponseRecorder {
	t.Helper()
	rec := e.do(http.MethodPost, "/v1/auth/passkey/options", "", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("sign-in options = %d %s", rec.Code, rec.Body)
	}
	c := readChallenge(t, rec.Body.Bytes())
	if c.Options.RPID != "example.com" || c.Options.UserVerification != "required" || len(c.Options.AllowCredentials) != 0 {
		t.Fatalf("sign-in options = %s", rec.Body)
	}
	body, _ := json.Marshal(map[string]any{"challenge_id": c.ChallengeID, "credential": json.RawMessage(a.assert(t, c.Options.Challenge, flags, replay))})
	return e.do(http.MethodPost, "/v1/auth/passkey/verify", string(body), "", "")
}

func cookieFrom(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == "mb_session" && strings.HasPrefix(c.Value, "mbs_") {
			return c.Value
		}
	}
	t.Fatalf("no session cookie: %d %s", rec.Code, rec.Body)
	return ""
}

func TestPasskeys_RegisterSignInAndRemove(t *testing.T) {
	env := newSignInEnv(t)
	ada := env.signIn(t, "ada@example.org")
	listPasskeys := func(cookie string) []passkeyJSON {
		t.Helper()
		rec := env.do(http.MethodGet, "/v1/me/passkeys", "", cookie, "")
		var out struct {
			Passkeys []passkeyJSON `json:"passkeys"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("list = %d %s", rec.Code, rec.Body)
		}
		return out.Passkeys
	}
	if got := listPasskeys(ada); len(got) != 0 {
		t.Fatalf("passkeys = %+v", got)
	}

	// Registration asks for a discoverable credential with user
	// verification on this host.
	rec := env.do(http.MethodPost, "/v1/me/passkeys/options", "", ada, origin)
	c := readChallenge(t, rec.Body.Bytes())
	if c.Options.RP.ID != "example.com" || c.Options.AuthenticatorSelection.ResidentKey != "required" ||
		c.Options.AuthenticatorSelection.UserVerification != "required" || len(c.Options.ExcludeCredentials) != 0 {
		t.Fatalf("creation options = %s", rec.Body)
	}
	laptop := newAuthenticator(t)
	body, _ := json.Marshal(map[string]any{"challenge_id": c.ChallengeID, "credential": json.RawMessage(laptop.register(t, c, flagUP|flagUV|flagAT)), "name": " Laptop "})
	rec = env.do(http.MethodPost, "/v1/me/passkeys", string(body), ada, origin)
	var added passkeyJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &added); err != nil || rec.Code != http.StatusCreated || added.Name != "Laptop" || added.LastUsedAt != nil {
		t.Fatalf("add = %d %s", rec.Code, rec.Body)
	}
	// A challenge works once.
	assertProblem(t, env.do(http.MethodPost, "/v1/me/passkeys", string(body), ada, origin), http.StatusBadRequest, "auth.passkey_invalid")
	// Registering again excludes the passkey the account has.
	rec = env.do(http.MethodPost, "/v1/me/passkeys/options", "", ada, origin)
	if c := readChallenge(t, rec.Body.Bytes()); len(c.Options.ExcludeCredentials) != 1 {
		t.Fatalf("creation options = %s", rec.Body)
	}
	// An authenticator without user verification is refused.
	assertProblem(t, env.addPasskeyFor(t, ada, newAuthenticator(t), "Key", flagUP|flagAT), http.StatusBadRequest, "auth.passkey_invalid")
	// So is a name that is too long.
	assertProblem(t, env.addPasskeyFor(t, ada, newAuthenticator(t), strings.Repeat("n", 101), flagUP|flagUV|flagAT), http.StatusBadRequest, "problem.bad_request")

	// Signing in with the passkey starts a passkey session.
	rec = env.passkeySignIn(t, laptop, flagUP|flagUV, false)
	var me meJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil || rec.Code != http.StatusOK || me.Actor.ID != testHumanID {
		t.Fatalf("passkey sign-in = %d %s", rec.Code, rec.Body)
	}
	fresh := cookieFrom(t, rec)
	rec = env.do(http.MethodGet, "/v1/me/sessions", "", fresh, "")
	if !strings.Contains(rec.Body.String(), `"credential_kind":"passkey"`) {
		t.Fatalf("sessions = %s", rec.Body)
	}
	if got := listPasskeys(fresh); len(got) != 1 || got[0].LastUsedAt == nil {
		t.Fatalf("passkeys after sign-in = %+v", got)
	}

	// A reused signature counter, a missing user verification flag, a
	// wrong origin and an unknown passkey are refused.
	assertProblem(t, env.passkeySignIn(t, laptop, flagUP|flagUV, true), http.StatusBadRequest, "auth.passkey_invalid")
	assertProblem(t, env.passkeySignIn(t, laptop, flagUP, false), http.StatusBadRequest, "auth.passkey_invalid")
	laptop.origin = "https://evil.example"
	assertProblem(t, env.passkeySignIn(t, laptop, flagUP|flagUV, false), http.StatusBadRequest, "auth.passkey_invalid")
	laptop.origin = origin
	stranger := newAuthenticator(t)
	stranger.handle = []byte("someone")
	assertProblem(t, env.passkeySignIn(t, stranger, flagUP|flagUV, false), http.StatusBadRequest, "auth.passkey_invalid")
	// A sign-in challenge works once.
	rec = env.do(http.MethodPost, "/v1/auth/passkey/options", "", "", "")
	sc := readChallenge(t, rec.Body.Bytes())
	body, _ = json.Marshal(map[string]any{"challenge_id": sc.ChallengeID, "credential": json.RawMessage(laptop.assert(t, sc.Options.Challenge, flagUP|flagUV, false))})
	if rec := env.do(http.MethodPost, "/v1/auth/passkey/verify", string(body), "", ""); rec.Code != http.StatusOK {
		t.Fatalf("verify = %d %s", rec.Code, rec.Body)
	}
	assertProblem(t, env.do(http.MethodPost, "/v1/auth/passkey/verify", string(body), "", ""), http.StatusBadRequest, "auth.passkey_invalid")

	// Only sessions manage passkeys, and changes need a recent sign-in.
	assertProblem(t, env.get("/v1/me/passkeys", "Bearer "+env.token), http.StatusUnauthorized, "problem.unauthorized")
	env.clock.Advance(11 * time.Minute)
	assertProblem(t, env.do(http.MethodPost, "/v1/me/passkeys/options", "", fresh, origin), http.StatusForbidden, "auth.reauthentication_required")
	assertProblem(t, env.do(http.MethodDelete, "/v1/me/passkeys/"+added.ID, "", fresh, origin), http.StatusForbidden, "auth.reauthentication_required")
	recent := cookieFrom(t, env.passkeySignIn(t, laptop, flagUP|flagUV, false))
	grace := env.signIn(t, "grace@example.org")
	assertProblem(t, env.do(http.MethodDelete, "/v1/me/passkeys/"+added.ID, "", grace, origin), http.StatusNotFound, "problem.not_found")
	if rec := env.do(http.MethodDelete, "/v1/me/passkeys/"+added.ID, "", recent, origin); rec.Code != http.StatusNoContent {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	assertProblem(t, env.do(http.MethodDelete, "/v1/me/passkeys/"+added.ID, "", recent, origin), http.StatusNotFound, "problem.not_found")
	// A removed passkey no longer signs in.
	assertProblem(t, env.passkeySignIn(t, laptop, flagUP|flagUV, false), http.StatusBadRequest, "auth.passkey_invalid")
}
