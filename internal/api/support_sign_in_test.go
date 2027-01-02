package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// supportDo sends a request to the support endpoints, with a contact's
// session cookie and an Origin when given.
func (e *itemsEnv) supportDo(method, path, body, cookie, origin string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		req.Header.Set("Cookie", contactCookie+"="+cookie)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	return rec
}

func (e *itemsEnv) withMail() *fakeMailer {
	mailer := &fakeMailer{}
	e.api.opts.Mailer, e.api.opts.EmailText = mailer, codeText{}
	return mailer
}

func lastCodeIn(t *testing.T, m *fakeMailer) string {
	t.Helper()
	if len(m.sent) == 0 {
		t.Fatal("no email sent")
	}
	_, after, _ := strings.Cut(m.sent[len(m.sent)-1].Body, "code=")
	code, _, _ := strings.Cut(after, " ")
	return code
}

// contactSignIn signs in an address on the support pages and returns
// the session cookie's value.
func (e *itemsEnv) contactSignIn(t *testing.T, m *fakeMailer, email string) string {
	t.Helper()
	if rec := e.supportDo(http.MethodPost, "/v1/support/email-code", `{"email":"`+email+`"}`, "", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("request code = %d %s", rec.Code, rec.Body)
	}
	rec := e.supportDo(http.MethodPost, "/v1/support/email-code/verify", `{"email":"`+email+`","code":"`+strings.ToLower(lastCodeIn(t, m))+`"}`, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("verify = %d %s", rec.Code, rec.Body)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == contactCookie && c.HttpOnly && c.Secure && c.SameSite == http.SameSiteLaxMode && c.Path == "/v1/support" &&
			strings.HasPrefix(c.Value, "mbk_") {
			return c.Value
		}
	}
	t.Fatalf("no contact cookie: %v", rec.Header())
	return ""
}

type supportMe struct {
	Email   string `json:"email"`
	Contact *struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
		Locale      string `json:"locale"`
	} `json:"contact"`
}

func (e *itemsEnv) supportMe(t *testing.T, cookie string) supportMe {
	t.Helper()
	rec := e.supportDo(http.MethodGet, "/v1/support/me", "", cookie, "")
	var me supportMe
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &me) != nil {
		t.Fatalf("support me = %d %s", rec.Code, rec.Body)
	}
	return me
}

func TestSupport_IntakePage(t *testing.T) {
	env := newItemsEnv(t)
	env.withIntakes(t)
	rec := env.supportDo(http.MethodGet, "/v1/support/intakes/security", "", "", "")
	var got map[string]any
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("intake page = %d %s", rec.Code, rec.Body)
	}
	if len(got) != 5 || got["key"] != "security" || got["name"] != "Security" || got["kind"] != "security" || got["accepting"] != true {
		t.Fatalf("intake page = %v", got)
	}
	assertProblem(t, env.supportDo(http.MethodGet, "/v1/support/intakes/sales", "", "", ""), http.StatusNotFound, "intake.not_found")
}

func TestSupport_SignIn(t *testing.T) {
	env := newItemsEnv(t)
	mailer := env.withMail()

	// Without an intake that takes submissions, nobody gets a code, and
	// the answer is the same.
	if rec := env.supportDo(http.MethodPost, "/v1/support/email-code", `{"email":"new@example.com"}`, "", ""); rec.Code != http.StatusAccepted || rec.Body.Len() != 0 {
		t.Fatalf("request code = %d %s", rec.Code, rec.Body)
	}
	if len(mailer.sent) != 0 {
		t.Fatalf("sent %+v", mailer.sent)
	}
	assertProblem(t, env.supportDo(http.MethodPost, "/v1/support/email-code", `{"email":"nope"}`, "", ""), http.StatusBadRequest, "problem.bad_request")

	env.withIntakes(t)
	if rec := env.supportDo(http.MethodPost, "/v1/support/email-code", `{"email":"New@Example.com"}`, "", "", "Accept-Language", "de"); rec.Code != http.StatusAccepted {
		t.Fatalf("request code = %d", rec.Code)
	}
	if len(mailer.sent) != 1 {
		t.Fatalf("sent %d emails", len(mailer.sent))
	}
	sent := mailer.sent[0]
	if sent.To != "new@example.com" || sent.Language != "de" || !strings.Contains(sent.Subject, "email.support_code.subject") ||
		!strings.Contains(sent.Body, "minutes=10") {
		t.Fatalf("email = %+v", sent)
	}
	code := lastCodeIn(t, mailer)

	// A wrong code, and the right one for another address, don't work.
	assertProblem(t, env.supportDo(http.MethodPost, "/v1/support/email-code/verify", `{"email":"new@example.com","code":"0000-0000"}`, "", ""),
		http.StatusBadRequest, "auth.code_invalid")
	assertProblem(t, env.supportDo(http.MethodPost, "/v1/support/email-code/verify", `{"email":"other@example.com","code":"`+code+`"}`, "", ""),
		http.StatusBadRequest, "auth.code_invalid")
	rec := env.supportDo(http.MethodPost, "/v1/support/email-code/verify", `{"email":"NEW@example.com","code":"`+code+`"}`, "", "")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("verify = %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	var me supportMe
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil || me.Email != "new@example.com" || me.Contact != nil {
		t.Fatalf("signed in = %s", rec.Body)
	}
	// A code works once.
	assertProblem(t, env.supportDo(http.MethodPost, "/v1/support/email-code/verify", `{"email":"new@example.com","code":"`+code+`"}`, "", ""),
		http.StatusBadRequest, "auth.code_invalid")

	// Signing in creates no contact and writes no event.
	head := env.headSeq(t)
	cookie := env.contactSignIn(t, mailer, "ada@example.com")
	if me := env.supportMe(t, cookie); me.Email != "ada@example.com" || me.Contact != nil {
		t.Fatalf("me = %+v", me)
	}
	if env.headSeq(t) != head {
		t.Fatal("signing in wrote an event")
	}
	// Once the address sends a request, the session shows its contact.
	app := env.issue(t, filesAppActor, "", "requests:read", "requests:submit")
	decodeResult(t, env.sendAs(t, app, "submitRequest", submit(request1, message1, intake1, "ada@example.com", "Export is broken", "It fails.")))
	if me := env.supportMe(t, cookie); me.Contact == nil || me.Contact.DisplayName != "ada" || me.Contact.ID == "" {
		t.Fatalf("me = %+v", me)
	}

	// The contact's session works for nothing outside /v1/support.
	for _, path := range []string{"/v1/me", "/v1/requests", "/v1/projects"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Cookie", contactCookie+"="+cookie)
		rec := httptest.NewRecorder()
		env.api.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s with a contact session = %d", path, rec.Code)
		}
	}
	// And a member's token doesn't make anyone a contact.
	req := httptest.NewRequest(http.MethodGet, "/v1/support/me", nil)
	req.Header.Set("Authorization", "Bearer "+env.token)
	rec = httptest.NewRecorder()
	env.api.ServeHTTP(rec, req)
	assertProblem(t, rec, http.StatusUnauthorized, "problem.unauthorized")

	// Signing out needs the workspace's own origin.
	assertProblem(t, env.supportDo(http.MethodPost, "/v1/support/sign-out", "", cookie, ""), http.StatusForbidden, "problem.forbidden")
	assertProblem(t, env.supportDo(http.MethodPost, "/v1/support/sign-out", "", cookie, "https://evil.example.net"), http.StatusForbidden, "problem.forbidden")
	rec = env.supportDo(http.MethodPost, "/v1/support/sign-out", "", cookie, "https://example.com")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("sign out = %d %s", rec.Code, rec.Body)
	}
	if c := rec.Result().Cookies(); len(c) != 1 || c[0].Name != contactCookie || c[0].MaxAge >= 0 || c[0].Path != "/v1/support" {
		t.Fatalf("sign-out cookie = %+v", c)
	}
	assertProblem(t, env.supportDo(http.MethodGet, "/v1/support/me", "", cookie, ""), http.StatusUnauthorized, "problem.unauthorized")
	assertProblem(t, env.supportDo(http.MethodPost, "/v1/support/sign-out", "", cookie, "https://example.com"), http.StatusUnauthorized, "problem.unauthorized")
}

func TestSupport_SessionExpiry(t *testing.T) {
	env := newItemsEnv(t)
	mailer := env.withMail()
	env.withIntakes(t)
	cookie := env.contactSignIn(t, mailer, "ada@example.com")

	// In use, a session lasts 90 days at most.
	for range 3 {
		env.clock.Advance(25 * 24 * time.Hour)
		env.supportMe(t, cookie)
	}
	env.clock.Advance(15 * 24 * time.Hour)
	assertProblem(t, env.supportDo(http.MethodGet, "/v1/support/me", "", cookie, ""), http.StatusUnauthorized, "problem.unauthorized")

	// Unused, it ends after 30 days.
	cookie = env.contactSignIn(t, mailer, "ada@example.com")
	env.clock.Advance(29 * 24 * time.Hour)
	env.supportMe(t, cookie)
	env.clock.Advance(29 * 24 * time.Hour)
	env.supportMe(t, cookie)
	env.clock.Advance(30 * 24 * time.Hour)
	assertProblem(t, env.supportDo(http.MethodGet, "/v1/support/me", "", cookie, ""), http.StatusUnauthorized, "problem.unauthorized")

	// The sweeper deletes what expired a day ago.
	n, err := env.db.DeleteExpiredContactSignIns(t.Context(), env.clock.Now().Add(-24*time.Hour))
	if err != nil || n == 0 {
		t.Fatalf("swept %d, %v", n, err)
	}
}

func TestSupport_CodeLimits(t *testing.T) {
	env := newItemsEnv(t)
	mailer := env.withMail()
	env.withRequest(t)

	// A contact's code is in their language.
	if rec := env.supportDo(http.MethodPost, "/v1/support/email-code", `{"email":"ada@example.com"}`, "", "", "Accept-Language", "de"); rec.Code != http.StatusAccepted {
		t.Fatalf("request code = %d", rec.Code)
	}
	if got := mailer.sent[len(mailer.sent)-1].Language; got != "en" {
		t.Fatalf("language = %q", got)
	}
	// Five wrong guesses use a code up.
	code := lastCodeIn(t, mailer)
	for range 5 {
		assertProblem(t, env.supportDo(http.MethodPost, "/v1/support/email-code/verify", `{"email":"ada@example.com","code":"0000-0000"}`, "", ""),
			http.StatusBadRequest, "auth.code_invalid")
	}
	assertProblem(t, env.supportDo(http.MethodPost, "/v1/support/email-code/verify", `{"email":"ada@example.com","code":"`+code+`"}`, "", ""),
		http.StatusBadRequest, "auth.code_invalid")

	// Five codes an hour per address.
	for range 4 {
		env.supportDo(http.MethodPost, "/v1/support/email-code", `{"email":"ada@example.com"}`, "", "")
	}
	before := len(mailer.sent)
	if rec := env.supportDo(http.MethodPost, "/v1/support/email-code", `{"email":"ada@example.com"}`, "", ""); rec.Code != http.StatusAccepted || len(mailer.sent) != before {
		t.Fatalf("sixth code = %d, %d emails", rec.Code, len(mailer.sent)-before)
	}
	// A new code replaces the earlier ones.
	env.clock.Advance(time.Hour + time.Minute)
	env.supportDo(http.MethodPost, "/v1/support/email-code", `{"email":"ada@example.com"}`, "", "")
	first := lastCodeIn(t, mailer)
	env.supportDo(http.MethodPost, "/v1/support/email-code", `{"email":"ada@example.com"}`, "", "")
	second := lastCodeIn(t, mailer)
	assertProblem(t, env.supportDo(http.MethodPost, "/v1/support/email-code/verify", `{"email":"ada@example.com","code":"`+first+`"}`, "", ""),
		http.StatusBadRequest, "auth.code_invalid")
	if rec := env.supportDo(http.MethodPost, "/v1/support/email-code/verify", `{"email":"ada@example.com","code":"`+second+`"}`, "", ""); rec.Code != http.StatusOK {
		t.Fatalf("the newest code = %d", rec.Code)
	}

	// Codes expire after 10 minutes.
	env.supportDo(http.MethodPost, "/v1/support/email-code", `{"email":"bob@example.com"}`, "", "")
	code = lastCodeIn(t, mailer)
	env.clock.Advance(10 * time.Minute)
	assertProblem(t, env.supportDo(http.MethodPost, "/v1/support/email-code/verify", `{"email":"bob@example.com","code":"`+code+`"}`, "", ""),
		http.StatusBadRequest, "auth.code_invalid")

	// A blocked contact gets no code.
	team := env.issue(t, testHumanID, "", "requests:read", "requests:write")
	detail, _ := env.request(t, team, request1)
	decodeResult(t, env.sendAs(t, team, "blockContact", map[string]any{"contact_actor_id": detail.Request.Contact.ID, "blocked": true}))
	env.clock.Advance(time.Hour + time.Minute)
	before = len(mailer.sent)
	if rec := env.supportDo(http.MethodPost, "/v1/support/email-code", `{"email":"ada@example.com"}`, "", ""); rec.Code != http.StatusAccepted || len(mailer.sent) != before {
		t.Fatalf("blocked contact's code = %d, %d emails", rec.Code, len(mailer.sent)-before)
	}

	// A contact still gets codes when no intake takes submissions.
	env.token = env.issue(t, testHumanID, "", "projects:write", "projects:read")
	team = env.issue(t, testHumanID, "", "requests:read", "requests:write")
	decodeResult(t, env.send(t, "updateIntake", map[string]any{"intake_id": intake1, "fields": map[string]any{"accepting": false}}))
	decodeResult(t, env.send(t, "updateIntake", map[string]any{"intake_id": intake2, "fields": map[string]any{"accepting": false}}))
	env.supportDo(http.MethodPost, "/v1/support/email-code", `{"email":"carol@example.com"}`, "", "")
	if len(mailer.sent) != before {
		t.Fatal("a code for a stranger while nothing accepts submissions")
	}
	decodeResult(t, env.sendAs(t, team, "blockContact", map[string]any{"contact_actor_id": detail.Request.Contact.ID, "blocked": false}))
	env.supportDo(http.MethodPost, "/v1/support/email-code", `{"email":"ada@example.com"}`, "", "")
	if len(mailer.sent) != before+1 {
		t.Fatal("no code for a contact while nothing accepts submissions")
	}
}
