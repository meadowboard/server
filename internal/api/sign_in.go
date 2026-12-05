package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/mail"
	"github.com/meadowboard/server/internal/store"
)

// Accounts is the control plane's sign-in data. *store.DB (control plane)
// implements it.
type Accounts interface {
	GetAccountByEmail(ctx context.Context, email string) (store.Account, error)
	CountEmailCodesSince(ctx context.Context, email string, since time.Time) (int, error)
	SaveEmailCode(ctx context.Context, c store.EmailCode) error
	UseEmailCode(ctx context.Context, email, workspaceID string, codeHash []byte, now time.Time) (bool, error)
	CreateSession(ctx context.Context, s store.Session, tokenHash []byte, auditID string) error
	GetSessionByHash(ctx context.Context, tokenHash []byte, now time.Time) (store.Session, error)
	ListSessions(ctx context.Context, accountID, workspaceID string, now time.Time) ([]store.Session, error)
	EndSession(ctx context.Context, accountID, workspaceID, sessionID, auditID string, at time.Time) error
	EndAllSessions(ctx context.Context, accountID, workspaceID string, newID func() string, at time.Time) (int, error)
	EnsureAccount(ctx context.Context, a store.NewAccount) (store.Account, error)

	GetAccount(ctx context.Context, id string) (store.Account, error)
	WebAuthnUserHandle(ctx context.Context, accountID string, handle []byte) ([]byte, error)
	GetAccountByWebAuthnHandle(ctx context.Context, handle []byte) (store.Account, error)
	SaveAuthChallenge(ctx context.Context, c store.AuthChallenge) error
	UseAuthChallenge(ctx context.Context, id, kind, workspaceID string, now time.Time) (store.AuthChallenge, error)
	ListPasskeys(ctx context.Context, accountID string) ([]store.Passkey, error)
	AddPasskey(ctx context.Context, p store.Passkey, workspaceID, sessionID, auditID string) error
	UsePasskey(ctx context.Context, id string, signCount uint32, record []byte, at time.Time) error
	RemovePasskey(ctx context.Context, accountID, id, workspaceID, sessionID, auditID string, at time.Time) error
	GetAccountByOIDCSubject(ctx context.Context, providerID, subject string) (store.Account, string, error)
	AddOIDCCredential(ctx context.Context, c store.OIDCCredential, workspaceID, sessionID, auditID string) error
	UseOIDCCredential(ctx context.Context, id string, at time.Time) error
	ListOIDCProviders(ctx context.Context, workspaceID string) ([]store.StoredOIDCProvider, error)
	GetOIDCProvider(ctx context.Context, id string) (store.StoredOIDCProvider, error)
	AddWorkspaceOIDCProvider(ctx context.Context, p store.StoredOIDCProvider, limit int, c store.OIDCProviderChange) (store.StoredOIDCProvider, error)
	UpdateWorkspaceOIDCProvider(ctx context.Context, p store.StoredOIDCProvider, c store.OIDCProviderChange) (store.StoredOIDCProvider, error)
	RemoveWorkspaceOIDCProvider(ctx context.Context, workspaceID, id string, c store.OIDCProviderChange) error
}

// EmailText formats localised email text. *locales.Catalog implements it.
type EmailText interface {
	Format(acceptLanguage, key string, args map[string]any) string
	// Locale returns the supported locale that best matches an
	// Accept-Language value.
	Locale(acceptLanguage string) string
}

// Email codes (specs/auth.md, Email codes).
const (
	emailCodeValidity = 10 * time.Minute
	emailCodesPerHour = 5
	sessionCookie     = "mb_session"
)

// crockford is the alphabet of sign-in codes.
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// newEmailCode returns 8 random Crockford base32 characters.
func newEmailCode() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = crockford[b[i]&31]
	}
	return string(b)
}

// normalizeEmailCode reads a code as typed: case, spaces and hyphens are
// ignored, I and L read as 1 and O as 0.
func normalizeEmailCode(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		switch r {
		case ' ', '-':
		case 'I', 'L':
			b.WriteByte('1')
		case 'O':
			b.WriteByte('0')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// emailCodeHash binds a code to its address and workspace, so a stored
// hash can't be used for another.
func emailCodeHash(code, email, workspaceID string) []byte {
	sum := sha256.Sum256([]byte(workspaceID + "\x00" + strings.ToLower(email) + "\x00" + code))
	return sum[:]
}

func (a *API) signInAvailable(w http.ResponseWriter, r *http.Request) bool {
	if a.opts.Accounts == nil {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "problem.not_found")
		return false
	}
	return a.limits.allow(w, r, a.opts.Messages, "ip:"+a.clientIP(r), a.limits.requests)
}

// requestEmailCode is POST /v1/auth/email-code. It always answers 202, so
// it can't be used to find out who has an account.
func (a *API) requestEmailCode(w http.ResponseWriter, r *http.Request) {
	if !a.signInAvailable(w, r) {
		return
	}
	var in struct {
		Email string `json:"email"`
	}
	if !a.decodeJSONBody(w, r, &in, false) {
		return
	}
	if !plausibleEmail(in.Email) {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/email")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	if err := a.sendEmailCode(r.Context(), ws, in.Email, r.Header.Get("Accept-Language")); err != nil {
		a.opts.Log.ErrorContext(r.Context(), "send sign-in code", "err", err)
	}
	w.WriteHeader(http.StatusAccepted)
}

// sendEmailCode sends a code to a member of the workspace, or to someone
// with a pending invitation to it, and to nobody else.
func (a *API) sendEmailCode(ctx context.Context, ws Workspace, email, acceptLanguage string) error {
	now := a.opts.Clock.Now()
	acc, err := a.opts.Accounts.GetAccountByEmail(ctx, email)
	member := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if member {
		if _, err := a.opts.Directory.GetMemberRole(ctx, ws.ID, acc.ID); errors.Is(err, store.ErrNotFound) {
			member = false
		} else if err != nil {
			return err
		}
	}
	if !member {
		inv, err := ws.DB.PendingInvitationByEmail(ctx, email, now)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if acc.ID == "" {
			// No account yet: write in the language the browser asks for.
			acc = store.Account{Email: inv.Email, Locale: a.opts.EmailText.Locale(acceptLanguage)}
		}
	}
	sent, err := a.opts.Accounts.CountEmailCodesSince(ctx, acc.Email, now.Add(-time.Hour))
	if err != nil || sent >= emailCodesPerHour {
		return err
	}
	if a.opts.Mailer == nil {
		a.opts.Log.WarnContext(ctx, "a sign-in code was requested, but no mail server is configured (MB_SMTP_URL)")
		return nil
	}
	code := newEmailCode()
	if err := a.opts.Accounts.SaveEmailCode(ctx, store.EmailCode{ID: a.opts.IDs.NewID().String(), Email: acc.Email, WorkspaceID: ws.ID,
		CodeHash: emailCodeHash(code, acc.Email, ws.ID), CreatedAt: now, ExpiresAt: now.Add(emailCodeValidity)}); err != nil {
		return err
	}
	args := map[string]any{"code": code[:4] + "-" + code[4:], "workspace": ws.Slug, "minutes": int(emailCodeValidity / time.Minute)}
	return a.opts.Mailer.Send(ctx, mail.Message{To: acc.Email, Language: acc.Locale,
		Subject: a.opts.EmailText.Format(acc.Locale, "email.sign_in_code.subject", args),
		Body:    a.opts.EmailText.Format(acc.Locale, "email.sign_in_code.body", args)})
}

// plausibleEmail is a light check; the address is only ever compared
// with stored ones.
func plausibleEmail(s string) bool {
	at := strings.LastIndex(s, "@")
	return at > 0 && at < len(s)-1 && len(s) <= 320 && !strings.ContainsAny(s, " \r\n\t<>")
}

// verifyEmailCode is POST /v1/auth/email-code/verify.
func (a *API) verifyEmailCode(w http.ResponseWriter, r *http.Request) {
	if !a.signInAvailable(w, r) {
		return
	}
	var in struct {
		Email string `json:"email"`
		Code  string `json:"code"`
	}
	if !a.decodeJSONBody(w, r, &in, false) {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	now := a.opts.Clock.Now()
	code := normalizeEmailCode(in.Code)
	ok := plausibleEmail(in.Email) && len(code) == 8
	var err error
	if ok {
		ok, err = a.opts.Accounts.UseEmailCode(r.Context(), in.Email, ws.ID, emailCodeHash(code, in.Email, ws.ID), now)
		if err != nil {
			a.internalError(w, r, "check sign-in code", err)
			return
		}
	}
	var p Principal
	if ok {
		var acc store.Account
		acc, err = a.opts.Accounts.GetAccountByEmail(r.Context(), in.Email)
		if err == nil {
			p, err = a.sessionPrincipal(r.Context(), ws, acc.ID)
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) && !errors.Is(err, errUnauthenticated) {
			a.internalError(w, r, "sign in", err)
			return
		}
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, errUnauthenticated) {
			// Not a member (yet): sign in by accepting an invitation.
			p, err = a.acceptInvitation(r.Context(), ws, in.Email, r.Header.Get("Accept-Language"))
			if err != nil && !errors.Is(err, errUnauthenticated) {
				a.internalError(w, r, "accept invitation", err)
				return
			}
		}
		ok = err == nil
	}
	if !ok {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "auth.code_invalid")
		return
	}
	if !a.startSession(w, r, ws, p, "email_code") {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	a.getMe(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
}

// startSession creates a session for a signed-in person and sets its
// cookie, replacing any the request carried.
func (a *API) startSession(w http.ResponseWriter, r *http.Request, ws Workspace, p Principal, kind string) bool {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	token := "mbs_" + base64.RawURLEncoding.EncodeToString(raw)
	hash := sha256.Sum256([]byte(token))
	now := a.opts.Clock.Now()
	var ua *string
	if v := r.UserAgent(); v != "" {
		if len(v) > 512 {
			v = v[:512]
		}
		ua = &v
	}
	s := store.Session{ID: a.opts.IDs.NewID().String(), AccountID: p.Actor.AccountID, WorkspaceID: ws.ID, CredentialKind: kind,
		UserAgent: ua, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(store.SessionMaximum)}
	if err := a.opts.Accounts.CreateSession(r.Context(), s, hash[:], a.opts.IDs.NewID().String()); err != nil {
		a.internalError(w, r, "create session", err)
		return false
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, Secure: true,
		SameSite: http.SameSiteLaxMode, Expires: now.Add(store.SessionMaximum)})
	return true
}

// sessionPrincipal returns the principal of a person signed in to the
// workspace: their active human actor with their membership's role.
func (a *API) sessionPrincipal(ctx context.Context, ws Workspace, accountID string) (Principal, error) {
	actors, err := ws.DB.HumanActorsByAccount(ctx, []string{accountID})
	if err != nil {
		return Principal{}, err
	}
	actor, ok := actors[accountID]
	if !ok || actor.Status != "active" {
		return Principal{}, errUnauthenticated
	}
	role, err := a.roleOf(ctx, ws, actor)
	if err != nil {
		return Principal{}, err
	}
	return Principal{Actor: actor, OnBehalfOfID: actor.ID, Role: role, AllScopes: true}, nil
}

// principalFromSession authenticates the mb_session cookie. Requests that
// change something must come from the workspace's own origin.
func (a *API) principalFromSession(r *http.Request) (Principal, error) {
	c, err := r.Cookie(sessionCookie)
	if a.opts.Accounts == nil || err != nil || !strings.HasPrefix(c.Value, "mbs_") {
		return Principal{}, errUnauthenticated
	}
	ws, ok := WorkspaceFrom(r.Context())
	if !ok {
		return Principal{}, errors.New("api: no workspace in request context")
	}
	hash := sha256.Sum256([]byte(c.Value))
	s, err := a.opts.Accounts.GetSessionByHash(r.Context(), hash[:], a.opts.Clock.Now())
	if errors.Is(err, store.ErrNotFound) || (err == nil && s.WorkspaceID != ws.ID) {
		return Principal{}, errUnauthenticated
	}
	if err != nil {
		return Principal{}, err
	}
	p, err := a.sessionPrincipal(r.Context(), ws, s.AccountID)
	if err != nil {
		return Principal{}, err
	}
	p.SessionID, p.SignedInAt = s.ID, s.CreatedAt
	return p, nil
}

// sameOrigin reports whether a cookie-authenticated request may change
// something: safe methods always may, others need an Origin header for
// the host the request was sent to.
func sameOrigin(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	u, err := url.Parse(r.Header.Get("Origin"))
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

// signOut is POST /v1/auth/sign-out.
func (a *API) signOut(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	if p.SessionID == "" {
		writeProblem(w, r, a.opts.Messages, http.StatusUnauthorized, "problem.unauthorized")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	err := a.opts.Accounts.EndSession(r.Context(), p.Actor.AccountID, ws.ID, p.SessionID, a.opts.IDs.NewID().String(), a.opts.Clock.Now())
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		a.internalError(w, r, "sign out", err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}

type sessionJSON struct {
	ID             string    `json:"id"`
	CreatedAt      time.Time `json:"created_at"`
	LastSeenAt     time.Time `json:"last_seen_at"`
	ExpiresAt      time.Time `json:"expires_at"`
	CredentialKind string    `json:"credential_kind"`
	UserAgent      *string   `json:"user_agent"`
	Current        bool      `json:"current"`
}

// listSessions is GET /v1/me/sessions.
func (a *API) listSessions(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	if p.SessionID == "" {
		writeProblem(w, r, a.opts.Messages, http.StatusUnauthorized, "problem.unauthorized")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	list, err := a.opts.Accounts.ListSessions(r.Context(), p.Actor.AccountID, ws.ID, a.opts.Clock.Now())
	if err != nil {
		a.internalError(w, r, "list sessions", err)
		return
	}
	out := struct {
		Sessions []sessionJSON `json:"sessions"`
	}{[]sessionJSON{}}
	for _, s := range list {
		out.Sessions = append(out.Sessions, sessionJSON{ID: s.ID, CreatedAt: s.CreatedAt.UTC(), LastSeenAt: s.LastSeenAt.UTC(),
			ExpiresAt: s.Expiry().UTC(), CredentialKind: s.CredentialKind, UserAgent: s.UserAgent, Current: s.ID == p.SessionID})
	}
	writeJSON(w, http.StatusOK, out)
}

// endAllSessions is DELETE /v1/me/sessions: it signs the person out
// everywhere on this workspace, including here, and revokes every
// connection they approved, with its tokens.
func (a *API) endAllSessions(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	if p.SessionID == "" {
		writeProblem(w, r, a.opts.Messages, http.StatusUnauthorized, "problem.unauthorized")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	// Connections first: if ending the sessions fails, the person is still
	// signed in and can try again.
	if err := a.grants(ws).RevokeAllConnections(r.Context(), p.Actor.ID); err != nil {
		a.internalError(w, r, "revoke connections", err)
		return
	}
	a.streams.notify(ws.ID)
	if _, err := a.opts.Accounts.EndAllSessions(r.Context(), p.Actor.AccountID, ws.ID, func() string { return a.opts.IDs.NewID().String() },
		a.opts.Clock.Now()); err != nil {
		a.internalError(w, r, "end all sessions", err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}

// endSession is DELETE /v1/me/sessions/{sessionId}.
func (a *API) endSession(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	if p.SessionID == "" {
		writeProblem(w, r, a.opts.Messages, http.StatusUnauthorized, "problem.unauthorized")
		return
	}
	id := r.PathValue("sessionId")
	ws, _ := WorkspaceFrom(r.Context())
	err := errors.New("not a uuid")
	if isUUID(id) {
		err = a.opts.Accounts.EndSession(r.Context(), p.Actor.AccountID, ws.ID, id, a.opts.IDs.NewID().String(), a.opts.Clock.Now())
	}
	switch {
	case err == nil:
		if id == p.SessionID {
			http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
		}
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, store.ErrNotFound) || !isUUID(id):
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "problem.not_found")
	default:
		a.internalError(w, r, "end session", err)
	}
}
