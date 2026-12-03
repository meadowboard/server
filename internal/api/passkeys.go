package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/meadowboard/server/internal/store"
)

// Passkeys (specs/auth.md, Passkeys).
const (
	passkeyChallengeValidity = 5 * time.Minute
	// passkeyReauthWindow is how recently a session must have signed in
	// to add or remove a passkey.
	passkeyReauthWindow = 10 * time.Minute
	maxPasskeyName      = 100
)

// relyingParty returns the WebAuthn relying party for a request: the
// deployment's base domain when there is one, so a passkey works on every
// workspace, and otherwise the request's host. The origin is always the
// workspace host the request was sent to.
func (a *API) relyingParty(r *http.Request) (*webauthn.WebAuthn, error) {
	host := r.Host
	if h, _, err := net.SplitHostPort(r.Host); err == nil {
		host = h
	}
	rpID := host
	if a.opts.Routing.BaseDomain != "" {
		rpID = a.opts.Routing.BaseDomain
	}
	timeout := webauthn.TimeoutConfig{Enforce: true, Timeout: passkeyChallengeValidity, TimeoutUVD: passkeyChallengeValidity}
	return webauthn.New(&webauthn.Config{
		RPID:          rpID,
		RPDisplayName: "Meadowboard",
		RPOrigins:     []string{"https://" + r.Host},
		Timeouts:      webauthn.TimeoutsConfig{Login: timeout, Registration: timeout},
	})
}

// passkeyUser is an account as WebAuthn sees it.
type passkeyUser struct {
	handle      []byte
	name        string
	displayName string
	credentials []webauthn.Credential
	ids         []string // the stored passkey id of each credential
}

func (u *passkeyUser) WebAuthnID() []byte                         { return u.handle }
func (u *passkeyUser) WebAuthnName() string                       { return u.name }
func (u *passkeyUser) WebAuthnDisplayName() string                { return u.displayName }
func (u *passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

// loadPasskeyUser returns an account with its passkeys.
func (a *API) loadPasskeyUser(ctx context.Context, acc store.Account, handle []byte) (*passkeyUser, error) {
	list, err := a.opts.Accounts.ListPasskeys(ctx, acc.ID)
	if err != nil {
		return nil, err
	}
	u := &passkeyUser{handle: handle, name: acc.Email, displayName: acc.DisplayName}
	if u.displayName == "" {
		u.displayName = acc.Email
	}
	for _, pk := range list {
		var c webauthn.Credential
		if err := json.Unmarshal(pk.Record, &c); err != nil {
			return nil, err
		}
		c.ID, c.PublicKey, c.Authenticator.SignCount = pk.CredentialID, pk.PublicKey, pk.SignCount
		u.credentials = append(u.credentials, c)
		u.ids = append(u.ids, pk.ID)
	}
	return u, nil
}

type webAuthnChallengeJSON struct {
	ChallengeID string `json:"challenge_id"`
	Options     any    `json:"options"`
}

// saveChallenge stores the server's side of a ceremony and answers with
// the options for the browser.
func (a *API) saveChallenge(w http.ResponseWriter, r *http.Request, c store.AuthChallenge, session *webauthn.SessionData, options any) {
	state, err := json.Marshal(session)
	if err != nil {
		a.internalError(w, r, "passkey challenge", err)
		return
	}
	now := a.opts.Clock.Now()
	c.ID, c.State, c.CreatedAt, c.ExpiresAt = a.opts.IDs.NewID().String(), state, now, now.Add(passkeyChallengeValidity)
	if err := a.opts.Accounts.SaveAuthChallenge(r.Context(), c); err != nil {
		a.internalError(w, r, "passkey challenge", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, webAuthnChallengeJSON{ChallengeID: c.ID, Options: options})
}

// useChallenge uses up a challenge and returns its ceremony state.
func (a *API) useChallenge(ctx context.Context, id, kind string, ws Workspace) (store.AuthChallenge, webauthn.SessionData, error) {
	var session webauthn.SessionData
	if !isUUID(id) {
		return store.AuthChallenge{}, session, store.ErrNotFound
	}
	c, err := a.opts.Accounts.UseAuthChallenge(ctx, id, kind, ws.ID, a.opts.Clock.Now())
	if err != nil {
		return c, session, err
	}
	return c, session, json.Unmarshal(c.State, &session)
}

// passkeySignInOptions is POST /v1/auth/passkey/options.
func (a *API) passkeySignInOptions(w http.ResponseWriter, r *http.Request) {
	if !a.signInAvailable(w, r) {
		return
	}
	rp, err := a.relyingParty(r)
	if err != nil {
		a.internalError(w, r, "passkey relying party", err)
		return
	}
	assertion, session, err := rp.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		a.internalError(w, r, "passkey sign-in options", err)
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	a.saveChallenge(w, r, store.AuthChallenge{Kind: "passkey_assertion", WorkspaceID: ws.ID}, session, assertion.Response)
}

// verifyPasskeySignIn is POST /v1/auth/passkey/verify.
func (a *API) verifyPasskeySignIn(w http.ResponseWriter, r *http.Request) {
	if !a.signInAvailable(w, r) {
		return
	}
	var in struct {
		ChallengeID string          `json:"challenge_id"`
		Credential  json.RawMessage `json:"credential"`
	}
	if !a.decodeJSONBody(w, r, &in, false) {
		return
	}
	invalid := func(reason string, err error) {
		a.opts.Log.InfoContext(r.Context(), "passkey sign-in refused", "reason", reason, "err", err)
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "auth.passkey_invalid")
	}
	ws, _ := WorkspaceFrom(r.Context())
	parsed, err := protocol.ParseCredentialRequestResponseBytes(in.Credential)
	if err != nil {
		invalid("unreadable credential", err)
		return
	}
	_, session, err := a.useChallenge(r.Context(), in.ChallengeID, "passkey_assertion", ws)
	if errors.Is(err, store.ErrNotFound) {
		invalid("unknown or used challenge", nil)
		return
	}
	if err != nil {
		a.internalError(w, r, "passkey challenge", err)
		return
	}
	rp, err := a.relyingParty(r)
	if err != nil {
		a.internalError(w, r, "passkey relying party", err)
		return
	}
	// The handler finds the account by the passkey's user handle. Store
	// failures are kept apart so they answer 500, not 400.
	var acc store.Account
	var user *passkeyUser
	var internal error
	handler := func(_, userHandle []byte) (webauthn.User, error) {
		acc, internal = a.opts.Accounts.GetAccountByWebAuthnHandle(r.Context(), userHandle)
		if errors.Is(internal, store.ErrNotFound) {
			internal = nil
			return nil, errors.New("unknown user handle")
		}
		if internal != nil {
			return nil, internal
		}
		user, internal = a.loadPasskeyUser(r.Context(), acc, userHandle)
		return user, internal
	}
	cred, err := rp.ValidateDiscoverableLogin(handler, session, parsed)
	if internal != nil {
		a.internalError(w, r, "passkey sign-in", internal)
		return
	}
	if err != nil {
		invalid("verification failed", err)
		return
	}
	if cred.Authenticator.CloneWarning {
		invalid("signature counter went back", nil)
		return
	}
	i := slices.IndexFunc(user.credentials, func(c webauthn.Credential) bool { return string(c.ID) == string(cred.ID) })
	record, err := json.Marshal(cred)
	if err == nil && i >= 0 {
		err = a.opts.Accounts.UsePasskey(r.Context(), user.ids[i], cred.Authenticator.SignCount, record, a.opts.Clock.Now())
	}
	if err != nil || i < 0 {
		a.internalError(w, r, "passkey sign-in", errors.Join(err, errors.New("the verified passkey is not stored")))
		return
	}
	p, err := a.sessionPrincipal(r.Context(), ws, acc.ID)
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, errUnauthenticated) {
		// Not a member (yet): sign in by accepting an invitation.
		p, err = a.acceptInvitation(r.Context(), ws, acc.Email, r.Header.Get("Accept-Language"))
	}
	if errors.Is(err, errUnauthenticated) {
		invalid("not a member", nil)
		return
	}
	if err != nil {
		a.internalError(w, r, "passkey sign-in", err)
		return
	}
	if !a.startSession(w, r, ws, p, "passkey") {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	a.getMe(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
}

// sessionFor answers 401 for a request without a session, and 403 when
// the session signed in too long ago for a change to passkeys.
func (a *API) sessionFor(w http.ResponseWriter, r *http.Request, reauth bool) (Principal, bool) {
	p, _ := PrincipalFrom(r.Context())
	if p.SessionID == "" {
		writeProblem(w, r, a.opts.Messages, http.StatusUnauthorized, "problem.unauthorized")
		return p, false
	}
	if reauth && a.opts.Clock.Now().Sub(p.SignedInAt) > passkeyReauthWindow {
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "auth.reauthentication_required")
		return p, false
	}
	return p, true
}

// registeringUser returns the signed-in person as a WebAuthn user, giving
// the account a user handle if it has none yet.
func (a *API) registeringUser(ctx context.Context, p Principal) (*passkeyUser, error) {
	acc, err := a.opts.Accounts.GetAccount(ctx, p.Actor.AccountID)
	if err != nil {
		return nil, err
	}
	handle := make([]byte, 32)
	_, _ = rand.Read(handle)
	if handle, err = a.opts.Accounts.WebAuthnUserHandle(ctx, acc.ID, handle); err != nil {
		return nil, err
	}
	return a.loadPasskeyUser(ctx, acc, handle)
}

// passkeyRegistrationOptions is POST /v1/me/passkeys/options.
func (a *API) passkeyRegistrationOptions(w http.ResponseWriter, r *http.Request) {
	p, ok := a.sessionFor(w, r, true)
	if !ok {
		return
	}
	user, err := a.registeringUser(r.Context(), p)
	if err != nil {
		a.internalError(w, r, "passkey registration options", err)
		return
	}
	rp, err := a.relyingParty(r)
	if err != nil {
		a.internalError(w, r, "passkey relying party", err)
		return
	}
	exclude := make([]protocol.CredentialDescriptor, 0, len(user.credentials))
	for _, c := range user.credentials {
		exclude = append(exclude, c.Descriptor())
	}
	creation, session, err := rp.BeginRegistration(user,
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(), UserVerification: protocol.VerificationRequired}),
		webauthn.WithConveyancePreference(protocol.PreferNoAttestation),
		webauthn.WithExclusions(exclude))
	if err != nil {
		a.internalError(w, r, "passkey registration options", err)
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	a.saveChallenge(w, r, store.AuthChallenge{Kind: "passkey_registration", WorkspaceID: ws.ID, AccountID: &p.Actor.AccountID,
		SessionID: &p.SessionID}, session, creation.Response)
}

type passkeyJSON struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

func toPasskeyJSON(pk store.Passkey) passkeyJSON {
	j := passkeyJSON{ID: pk.ID, Name: pk.Name, CreatedAt: pk.CreatedAt.UTC()}
	if pk.LastUsedAt != nil {
		t := pk.LastUsedAt.UTC()
		j.LastUsedAt = &t
	}
	return j
}

// addPasskey is POST /v1/me/passkeys.
func (a *API) addPasskey(w http.ResponseWriter, r *http.Request) {
	p, ok := a.sessionFor(w, r, true)
	if !ok {
		return
	}
	var in struct {
		ChallengeID string          `json:"challenge_id"`
		Credential  json.RawMessage `json:"credential"`
		Name        string          `json:"name"`
	}
	if !a.decodeJSONBody(w, r, &in, false) {
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > maxPasskeyName {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/name")
		return
	}
	invalid := func(reason string, err error) {
		a.opts.Log.InfoContext(r.Context(), "passkey registration refused", "reason", reason, "err", err)
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "auth.passkey_invalid")
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(in.Credential)
	if err != nil {
		invalid("unreadable credential", err)
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	c, session, err := a.useChallenge(r.Context(), in.ChallengeID, "passkey_registration", ws)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (c.AccountID == nil || *c.AccountID != p.Actor.AccountID ||
		c.SessionID == nil || *c.SessionID != p.SessionID)) {
		invalid("unknown, used or someone else's challenge", nil)
		return
	}
	if err != nil {
		a.internalError(w, r, "passkey challenge", err)
		return
	}
	user, err := a.registeringUser(r.Context(), p)
	if err != nil {
		a.internalError(w, r, "add passkey", err)
		return
	}
	rp, err := a.relyingParty(r)
	if err != nil {
		a.internalError(w, r, "passkey relying party", err)
		return
	}
	cred, err := rp.CreateCredential(user, session, parsed)
	if err != nil {
		invalid("verification failed", err)
		return
	}
	record, err := json.Marshal(cred)
	if err != nil {
		a.internalError(w, r, "add passkey", err)
		return
	}
	now := a.opts.Clock.Now()
	pk := store.Passkey{ID: a.opts.IDs.NewID().String(), AccountID: p.Actor.AccountID, Name: name, CredentialID: cred.ID,
		PublicKey: cred.PublicKey, SignCount: cred.Authenticator.SignCount, Record: record, CreatedAt: now}
	err = a.opts.Accounts.AddPasskey(r.Context(), pk, ws.ID, p.SessionID, a.opts.IDs.NewID().String())
	if errors.Is(err, store.ErrDuplicate) {
		invalid("credential already registered", nil)
		return
	}
	if err != nil {
		a.internalError(w, r, "add passkey", err)
		return
	}
	writeJSON(w, http.StatusCreated, toPasskeyJSON(pk))
}

// listPasskeys is GET /v1/me/passkeys.
func (a *API) listPasskeys(w http.ResponseWriter, r *http.Request) {
	p, ok := a.sessionFor(w, r, false)
	if !ok {
		return
	}
	list, err := a.opts.Accounts.ListPasskeys(r.Context(), p.Actor.AccountID)
	if err != nil {
		a.internalError(w, r, "list passkeys", err)
		return
	}
	out := struct {
		Passkeys []passkeyJSON `json:"passkeys"`
	}{[]passkeyJSON{}}
	for _, pk := range list {
		out.Passkeys = append(out.Passkeys, toPasskeyJSON(pk))
	}
	writeJSON(w, http.StatusOK, out)
}

// removePasskey is DELETE /v1/me/passkeys/{passkeyId}. Email codes always
// remain a way to sign in, so removing the last passkey is allowed.
func (a *API) removePasskey(w http.ResponseWriter, r *http.Request) {
	p, ok := a.sessionFor(w, r, true)
	if !ok {
		return
	}
	id := r.PathValue("passkeyId")
	ws, _ := WorkspaceFrom(r.Context())
	err := store.ErrNotFound
	if isUUID(id) {
		err = a.opts.Accounts.RemovePasskey(r.Context(), p.Actor.AccountID, id, ws.ID, p.SessionID, a.opts.IDs.NewID().String(), a.opts.Clock.Now())
	}
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, store.ErrNotFound):
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "problem.not_found")
	default:
		a.internalError(w, r, "remove passkey", err)
	}
}
