package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/auth"
	"github.com/meadowboard/server/internal/mail"
	"github.com/meadowboard/server/internal/store"
)

// Contacts sign in on support pages (specs/support-pages.md). Their
// session is separate from members' and works only under /v1/support/.
const (
	contactCookie            = "mb_contact"
	contactCookiePath        = "/v1/support"
	contactTokenPrefix       = "mbk_"
	contactCodesPerHour      = 5
	workspaceContactCodesPer = 200 // per hour
)

// supportCodeScope binds contacts' code hashes apart from members', so a
// code of one kind never signs in as the other.
func supportCodeScope(workspaceID string) string { return "support:" + workspaceID }

func (a *API) supportLimited(w http.ResponseWriter, r *http.Request) bool {
	return !a.limits.allow(w, r, a.opts.Messages, "ip:"+a.clientIP(r), a.limits.requests)
}

type supportIntakeJSON struct {
	Key           string `json:"key"`
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	DescriptionMD string `json:"description_md"`
	Accepting     bool   `json:"accepting"`
}

// getSupportIntake is GET /v1/support/intakes/{key}.
func (a *API) getSupportIntake(w http.ResponseWriter, r *http.Request) {
	if a.supportLimited(w, r) {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	n, err := ws.DB.SupportIntake(r.Context(), r.PathValue("key"))
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "intake.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "support intake", err)
		return
	}
	writeJSON(w, http.StatusOK, supportIntakeJSON{Key: n.Key, Name: n.Name, Kind: n.Kind, DescriptionMD: n.DescriptionMD, Accepting: n.Accepting})
}

// requestSupportEmailCode is POST /v1/support/email-code. It always
// answers 202, so it tells nobody whether a code was sent.
func (a *API) requestSupportEmailCode(w http.ResponseWriter, r *http.Request) {
	if a.supportLimited(w, r) {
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
	if err := a.sendSupportCode(r.Context(), ws, strings.ToLower(in.Email), r.Header.Get("Accept-Language")); err != nil {
		a.opts.Log.ErrorContext(r.Context(), "send support sign-in code", "err", err)
	}
	w.WriteHeader(http.StatusAccepted)
}

// sendSupportCode sends a code to an address when the workspace takes
// submissions or the address is a contact's, and never to a blocked
// contact or past the limits.
func (a *API) sendSupportCode(ctx context.Context, ws Workspace, email, acceptLanguage string) error {
	now := a.opts.Clock.Now()
	settings, err := ws.DB.Settings(ctx)
	if err != nil {
		return err
	}
	locale := ""
	c, err := ws.DB.ContactByEmail(ctx, email)
	switch {
	case err == nil:
		if c.Blocked {
			return nil
		}
		locale = c.Locale
	case errors.Is(err, store.ErrNotFound):
		if ok, err := ws.DB.AcceptsSubmissions(ctx); err != nil || !ok {
			return err
		}
	default:
		return err
	}
	byEmail, all, err := ws.DB.ContactCodesSince(ctx, email, now.Add(-time.Hour))
	if err != nil || byEmail >= contactCodesPerHour || all >= workspaceContactCodesPer {
		return err
	}
	if a.opts.Mailer == nil || a.opts.EmailText == nil {
		a.opts.Log.WarnContext(ctx, "a contact asked for a sign-in code, but no mail server is configured (MB_SMTP_URL)")
		return nil
	}
	if locale == "" {
		locale = a.opts.EmailText.Locale(acceptLanguage)
	}
	code := auth.NewEmailCode()
	if err := ws.DB.SaveContactCode(ctx, store.ContactCode{ID: a.opts.IDs.NewID().String(), Email: email,
		CodeHash: auth.EmailCodeHash(code, email, supportCodeScope(ws.ID)), CreatedAt: now, ExpiresAt: now.Add(auth.EmailCodeValidity)}); err != nil {
		return err
	}
	name := ws.Slug
	if settings.Name != nil && *settings.Name != "" {
		name = *settings.Name
	}
	args := map[string]any{"code": auth.FormatEmailCode(code), "workspace": name, "minutes": int(auth.EmailCodeValidity / time.Minute)}
	return a.opts.Mailer.Send(ctx, mail.Message{To: email, Language: locale,
		Subject: a.opts.EmailText.Format(locale, "email.support_code.subject", args),
		Body:    a.opts.EmailText.Format(locale, "email.support_code.body", args)})
}

// verifySupportEmailCode is POST /v1/support/email-code/verify.
func (a *API) verifySupportEmailCode(w http.ResponseWriter, r *http.Request) {
	if a.supportLimited(w, r) {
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
	email := strings.ToLower(in.Email)
	code := auth.NormalizeEmailCode(in.Code)
	ok := plausibleEmail(email) && len(code) == 8
	if ok {
		var err error
		ok, err = ws.DB.UseContactCode(r.Context(), email, auth.EmailCodeHash(code, email, supportCodeScope(ws.ID)), now)
		if err != nil {
			a.internalError(w, r, "check support sign-in code", err)
			return
		}
	}
	if !ok {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "auth.code_invalid")
		return
	}
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	token := contactTokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	hash := sha256.Sum256([]byte(token))
	s := store.ContactSession{ID: a.opts.IDs.NewID().String(), Email: email, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(store.SessionMaximum)}
	if err := ws.DB.CreateContactSession(r.Context(), s, hash[:]); err != nil {
		a.internalError(w, r, "create contact session", err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: contactCookie, Value: token, Path: contactCookiePath, HttpOnly: true, Secure: true,
		SameSite: http.SameSiteLaxMode, Expires: s.ExpiresAt})
	w.Header().Set("Cache-Control", "no-store")
	a.writeSupportMe(w, r, ws, s)
}

// contactSession authenticates the mb_contact cookie. Requests that
// change something must come from the workspace's own origin. ok is
// false when a response was written.
func (a *API) contactSession(w http.ResponseWriter, r *http.Request) (store.ContactSession, bool) {
	if a.supportLimited(w, r) {
		return store.ContactSession{}, false
	}
	ws, _ := WorkspaceFrom(r.Context())
	var s store.ContactSession
	err := errUnauthenticated
	if c, cerr := r.Cookie(contactCookie); cerr == nil && strings.HasPrefix(c.Value, contactTokenPrefix) {
		hash := sha256.Sum256([]byte(c.Value))
		s, err = ws.DB.ContactSessionByHash(r.Context(), hash[:], a.opts.Clock.Now())
		if errors.Is(err, store.ErrNotFound) {
			err = errUnauthenticated
		}
	}
	switch {
	case errors.Is(err, errUnauthenticated):
		writeProblem(w, r, a.opts.Messages, http.StatusUnauthorized, "problem.unauthorized")
		return s, false
	case err != nil:
		a.internalError(w, r, "read contact session", err)
		return s, false
	case !sameOrigin(r):
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "problem.forbidden")
		return s, false
	}
	w.Header().Set("Cache-Control", "no-store")
	return s, true
}

type supportContactJSON struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Locale      string `json:"locale"`
}

type supportMeJSON struct {
	Email   string              `json:"email"`
	Contact *supportContactJSON `json:"contact"`
}

func (a *API) writeSupportMe(w http.ResponseWriter, r *http.Request, ws Workspace, s store.ContactSession) {
	out := supportMeJSON{Email: s.Email}
	c, err := ws.DB.ContactByEmail(r.Context(), s.Email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		a.internalError(w, r, "read contact", err)
		return
	}
	if err == nil {
		out.Contact = &supportContactJSON{ID: c.ActorID, DisplayName: c.DisplayName, Locale: c.Locale}
	}
	writeJSON(w, http.StatusOK, out)
}

// getSupportMe is GET /v1/support/me.
func (a *API) getSupportMe(w http.ResponseWriter, r *http.Request) {
	s, ok := a.contactSession(w, r)
	if !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	a.writeSupportMe(w, r, ws, s)
}

// signOutSupport is POST /v1/support/sign-out.
func (a *API) signOutSupport(w http.ResponseWriter, r *http.Request) {
	s, ok := a.contactSession(w, r)
	if !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	if err := ws.DB.EndContactSession(r.Context(), s.ID); err != nil {
		a.internalError(w, r, "end contact session", err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: contactCookie, Value: "", Path: contactCookiePath, HttpOnly: true, Secure: true,
		SameSite: http.SameSiteLaxMode, MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}
