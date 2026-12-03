package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/mail"
	"github.com/meadowboard/server/internal/store"
)

// fakeAccounts keeps sign-in data in memory, with the same rules as the
// control-plane store.
type fakeAccounts struct {
	accounts map[string]store.Account // by lower-case email
	codes    []*fakeCode
	sessions map[string]*fakeSession // by token hash
}

type fakeCode struct {
	store.EmailCode
	attempts int
	used     bool
}

type fakeSession struct {
	store.Session
	hash string
}

func (f *fakeAccounts) GetAccountByEmail(_ context.Context, email string) (store.Account, error) {
	a, ok := f.accounts[strings.ToLower(email)]
	if !ok {
		return store.Account{}, store.ErrNotFound
	}
	return a, nil
}

func (f *fakeAccounts) CountEmailCodesSince(_ context.Context, email string, since time.Time) (int, error) {
	n := 0
	for _, c := range f.codes {
		if strings.EqualFold(c.Email, email) && !c.CreatedAt.Before(since) {
			n++
		}
	}
	return n, nil
}

func (f *fakeAccounts) SaveEmailCode(_ context.Context, c store.EmailCode) error {
	for _, old := range f.codes {
		if strings.EqualFold(old.Email, c.Email) && old.WorkspaceID == c.WorkspaceID {
			old.used = true
		}
	}
	f.codes = append(f.codes, &fakeCode{EmailCode: c})
	return nil
}

func (f *fakeAccounts) UseEmailCode(_ context.Context, email, ws string, hash []byte, now time.Time) (bool, error) {
	for i := len(f.codes) - 1; i >= 0; i-- {
		c := f.codes[i]
		if !strings.EqualFold(c.Email, email) || c.WorkspaceID != ws || c.used {
			continue
		}
		if !now.Before(c.ExpiresAt) || c.attempts >= store.EmailCodeAttempts {
			return false, nil
		}
		if subtle.ConstantTimeCompare(c.CodeHash, hash) != 1 {
			c.attempts++
			return false, nil
		}
		c.used = true
		return true, nil
	}
	return false, nil
}

func (f *fakeAccounts) CreateSession(_ context.Context, s store.Session, hash []byte, _ string) error {
	f.sessions[string(hash)] = &fakeSession{Session: s, hash: string(hash)}
	return nil
}

func (f *fakeAccounts) GetSessionByHash(_ context.Context, hash []byte, now time.Time) (store.Session, error) {
	s, ok := f.sessions[string(hash)]
	if !ok || !now.Before(s.Expiry()) {
		return store.Session{}, store.ErrNotFound
	}
	s.LastSeenAt = now
	return s.Session, nil
}

func (f *fakeAccounts) ListSessions(_ context.Context, account, ws string, now time.Time) ([]store.Session, error) {
	var out []store.Session
	for _, s := range f.sessions {
		if s.AccountID == account && s.WorkspaceID == ws && now.Before(s.Expiry()) {
			out = append(out, s.Session)
		}
	}
	return out, nil
}

func (f *fakeAccounts) EndSession(_ context.Context, account, ws, id, _ string, _ time.Time) error {
	for h, s := range f.sessions {
		if s.ID == id && s.AccountID == account && s.WorkspaceID == ws {
			delete(f.sessions, h)
			return nil
		}
	}
	return store.ErrNotFound
}

type fakeMailer struct{ sent []mail.Message }

func (f *fakeMailer) Send(_ context.Context, m mail.Message) error {
	f.sent = append(f.sent, m)
	return nil
}

// codeText puts the code and minutes in the email so the test can read
// them.
type codeText struct{}

func (codeText) Format(lang, key string, args map[string]any) string {
	return fmt.Sprintf("%s %s code=%v minutes=%v", lang, key, args["code"], args["minutes"])
}

type signInEnv struct {
	*proposalsEnv
	accounts *fakeAccounts
	mailer   *fakeMailer
}

func newSignInEnv(t *testing.T) *signInEnv {
	t.Helper()
	env := newProposalsEnv(t)
	accounts := &fakeAccounts{accounts: map[string]store.Account{
		"ada@example.org":   {ID: testHumanAccount, Email: "ada@example.org", Locale: "cs"},
		"grace@example.org": {ID: reviewerAccount, Email: "Grace@example.org", Locale: "en"},
		"lin@example.org":   {ID: "0193a5e0-0000-7000-8000-00000000b0ff", Email: "lin@example.org", Locale: "en"},
	}, sessions: map[string]*fakeSession{}}
	mailer := &fakeMailer{}
	env.api.opts.Accounts, env.api.opts.Mailer, env.api.opts.EmailText = accounts, mailer, codeText{}
	return &signInEnv{proposalsEnv: env, accounts: accounts, mailer: mailer}
}

func (e *signInEnv) do(method, path, body, cookie, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		req.Header.Set("Cookie", "mb_session="+cookie)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	return rec
}

// lastCode returns the code in the last email.
func (e *signInEnv) lastCode(t *testing.T) string {
	t.Helper()
	if len(e.mailer.sent) == 0 {
		t.Fatal("no email sent")
	}
	_, after, _ := strings.Cut(e.mailer.sent[len(e.mailer.sent)-1].Body, "code=")
	code, _, _ := strings.Cut(after, " ")
	return code
}

func (e *signInEnv) signIn(t *testing.T, email string) string {
	t.Helper()
	if rec := e.do(http.MethodPost, "/v1/auth/email-code", `{"email":"`+email+`"}`, "", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("request code = %d %s", rec.Code, rec.Body)
	}
	rec := e.do(http.MethodPost, "/v1/auth/email-code/verify", `{"email":"`+email+`","code":"`+strings.ToLower(e.lastCode(t))+`"}`, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("verify = %d %s", rec.Code, rec.Body)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == "mb_session" && c.HttpOnly && c.Secure && c.SameSite == http.SameSiteLaxMode && c.Path == "/" && strings.HasPrefix(c.Value, "mbs_") {
			return c.Value
		}
	}
	t.Fatalf("no session cookie: %v", rec.Header())
	return ""
}

func TestSignIn_EmailCode(t *testing.T) {
	env := newSignInEnv(t)

	// Unknown addresses and non-members get the same answer, and no email.
	for _, email := range []string{"nobody@example.org", "lin@example.org"} {
		if rec := env.do(http.MethodPost, "/v1/auth/email-code", `{"email":"`+email+`"}`, "", ""); rec.Code != http.StatusAccepted || rec.Body.Len() != 0 {
			t.Fatalf("%s = %d %s", email, rec.Code, rec.Body)
		}
	}
	if len(env.mailer.sent) != 0 {
		t.Fatalf("sent %+v", env.mailer.sent)
	}

	// A member gets a code in their language, valid for 10 minutes.
	if rec := env.do(http.MethodPost, "/v1/auth/email-code", `{"email":"ADA@example.org"}`, "", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("request = %d", rec.Code)
	}
	m := env.mailer.sent[0]
	code := env.lastCode(t)
	if m.To != "ada@example.org" || m.Language != "cs" || !strings.HasPrefix(m.Subject, "cs email.sign_in_code.subject") ||
		!strings.Contains(m.Body, "minutes=10") || len(code) != 9 || code[4] != '-' || strings.ContainsAny(code, "ILOU") {
		t.Fatalf("email = %+v", m)
	}

	// A wrong code, then the right one typed loosely.
	wrong := env.do(http.MethodPost, "/v1/auth/email-code/verify", `{"email":"ada@example.org","code":"0000-0000"}`, "", "")
	assertProblem(t, wrong, http.StatusBadRequest, "auth.code_invalid")
	typed := strings.ToLower(strings.ReplaceAll(code, "-", " "))
	rec := env.do(http.MethodPost, "/v1/auth/email-code/verify", `{"email":"ada@example.org","code":"`+typed+`"}`, "", "")
	var me meJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil || rec.Code != http.StatusOK || me.Actor.ID != testHumanID || me.Role != "member" {
		t.Fatalf("verify = %d %s", rec.Code, rec.Body)
	}
	// A code works once.
	assertProblem(t, env.do(http.MethodPost, "/v1/auth/email-code/verify", `{"email":"ada@example.org","code":"`+code+`"}`, "", ""), http.StatusBadRequest, "auth.code_invalid")
}

func TestSignIn_CodeLimits(t *testing.T) {
	env := newSignInEnv(t)
	request := func() {
		t.Helper()
		if rec := env.do(http.MethodPost, "/v1/auth/email-code", `{"email":"ada@example.org"}`, "", ""); rec.Code != http.StatusAccepted {
			t.Fatalf("request = %d", rec.Code)
		}
	}
	verify := func(code string) int {
		return env.do(http.MethodPost, "/v1/auth/email-code/verify", `{"email":"ada@example.org","code":"`+code+`"}`, "", "").Code
	}

	// A new code replaces the previous one.
	request()
	first := env.lastCode(t)
	request()
	if verify(first) != http.StatusBadRequest {
		t.Fatal("a replaced code still works")
	}
	// Five wrong guesses use a code up.
	request()
	code := env.lastCode(t)
	for range 5 {
		verify("ZZZZ-ZZZZ")
	}
	if verify(code) != http.StatusBadRequest {
		t.Fatal("the code works after five wrong guesses")
	}
	// It expires after 10 minutes.
	request()
	code = env.lastCode(t)
	env.clock.Advance(10 * time.Minute)
	if verify(code) != http.StatusBadRequest {
		t.Fatal("an expired code works")
	}
	// At most five emails an hour.
	sent := len(env.mailer.sent)
	request()
	if len(env.mailer.sent) != sent+1 {
		t.Fatalf("the fifth code wasn't sent")
	}
	request()
	if len(env.mailer.sent) != sent+1 {
		t.Fatal("a sixth code within an hour was sent")
	}
	env.clock.Advance(time.Hour)
	request()
	if len(env.mailer.sent) != sent+2 {
		t.Fatal("no code after the hour")
	}
}

func TestSessions_CookieListEndAndSignOut(t *testing.T) {
	env := newSignInEnv(t)
	first := env.signIn(t, "ada@example.org")
	second := env.signIn(t, "ada@example.org")

	if rec := env.do(http.MethodGet, "/v1/me", "", first, ""); rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("me with a session = %d %s", rec.Code, rec.Body)
	}
	rec := env.do(http.MethodGet, "/v1/me/sessions", "", second, "")
	var list struct {
		Sessions []sessionJSON `json:"sessions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK || len(list.Sessions) != 2 {
		t.Fatalf("sessions = %d %s", rec.Code, rec.Body)
	}
	var firstID string
	for _, s := range list.Sessions {
		if !s.Current {
			firstID = s.ID
		}
		if s.CredentialKind != "email_code" {
			t.Fatalf("session = %+v", s)
		}
	}

	// Changes need the workspace's own origin.
	body := `{"client_mutation_id":"` + mutationID(700) + `","name":"watchItem","version":1,"args":{"item_id":"` + item1 + `"}}`
	assertProblem(t, env.do(http.MethodPost, "/v1/mutations", body, second, ""), http.StatusForbidden, "problem.forbidden")
	assertProblem(t, env.do(http.MethodPost, "/v1/mutations", body, second, "https://evil.example.net"), http.StatusForbidden, "problem.forbidden")
	if rec := env.do(http.MethodPost, "/v1/mutations", body, second, "https://example.com"); rec.Code != http.StatusOK {
		t.Fatalf("same-origin mutation = %d %s", rec.Code, rec.Body)
	}

	// Ending the first session signs it out.
	if rec := env.do(http.MethodDelete, "/v1/me/sessions/"+firstID, "", second, "https://example.com"); rec.Code != http.StatusNoContent {
		t.Fatalf("end session = %d %s", rec.Code, rec.Body)
	}
	if rec := env.do(http.MethodGet, "/v1/me", "", first, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("ended session = %d", rec.Code)
	}
	if rec := env.do(http.MethodDelete, "/v1/me/sessions/"+firstID, "", second, "https://example.com"); rec.Code != http.StatusNotFound {
		t.Fatalf("ending it again = %d", rec.Code)
	}

	// Sessions are for people: a token can't list them.
	if rec := env.get("/v1/me/sessions", "Bearer "+env.token); rec.Code != http.StatusUnauthorized {
		t.Fatalf("sessions with a token = %d", rec.Code)
	}

	// Sign out clears the cookie and ends the session.
	rec = env.do(http.MethodPost, "/v1/auth/sign-out", "", second, "https://example.com")
	if rec.Code != http.StatusNoContent || !strings.Contains(rec.Header().Get("Set-Cookie"), "mb_session=;") {
		t.Fatalf("sign out = %d %v", rec.Code, rec.Header())
	}
	if rec := env.do(http.MethodGet, "/v1/me", "", second, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("after sign out = %d", rec.Code)
	}
}

func TestSessions_EndWithMembershipAndExpire(t *testing.T) {
	env := newSignInEnv(t)
	ada := env.signIn(t, "ada@example.org")
	grace := env.signIn(t, "grace@example.org")

	// Removing someone ends their sessions.
	delete(env.api.opts.Directory.(fakeDirectory), "role:"+reviewerAccount)
	if rec := env.do(http.MethodGet, "/v1/me", "", grace, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("removed member = %d", rec.Code)
	}
	// A session ends after 30 days without use...
	env.clock.Advance(29 * 24 * time.Hour)
	if rec := env.do(http.MethodGet, "/v1/me", "", ada, ""); rec.Code != http.StatusOK {
		t.Fatalf("after 29 days = %d", rec.Code)
	}
	env.clock.Advance(31 * 24 * time.Hour)
	if rec := env.do(http.MethodGet, "/v1/me", "", ada, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("after 31 idle days = %d", rec.Code)
	}
	// ...and after 90 days in any case.
	ada = env.signIn(t, "ada@example.org")
	for range 4 {
		env.clock.Advance(23 * 24 * time.Hour)
		env.do(http.MethodGet, "/v1/me", "", ada, "")
	}
	if rec := env.do(http.MethodGet, "/v1/me", "", ada, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("after 92 days = %d", rec.Code)
	}
}
