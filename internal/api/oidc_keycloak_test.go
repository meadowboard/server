package api

import (
	"errors"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/meadowboard/server/internal/system"
)

// keycloakRealm has a confidential client for the server and one person.
const keycloakRealm = `{
  "realm": "meadowboard",
  "enabled": true,
  "clients": [{
    "clientId": "meadowboard", "enabled": true, "publicClient": false, "secret": "s3cret",
    "clientAuthenticatorType": "client-secret", "standardFlowEnabled": true, "directAccessGrantsEnabled": false,
    "redirectUris": ["https://example.com/v1/auth/oidc/callback"],
    "attributes": {"pkce.code.challenge.method": "S256"}
  }],
  "users": [{
    "username": "kai", "email": "kai@example.com", "emailVerified": true, "firstName": "Kai", "lastName": "Example", "enabled": true,
    "credentials": [{"type": "password", "value": "kai-password", "temporary": false}]
  }]
}`

var loginFormAction = regexp.MustCompile(`<form[^>]*id="kc-form-login"[^>]*action="([^"]+)"`)

// TestOIDC_Keycloak signs in through a real Keycloak. It runs when
// MB_TEST_KEYCLOAK_IMAGE names the image, for example
// keycloak/keycloak:26.8.
func TestOIDC_Keycloak(t *testing.T) {
	image := os.Getenv("MB_TEST_KEYCLOAK_IMAGE")
	if image == "" || testing.Short() {
		t.Skip("set MB_TEST_KEYCLOAK_IMAGE to test against Keycloak")
	}
	ctx := t.Context()
	kc, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{Started: true, ContainerRequest: testcontainers.ContainerRequest{
		Image:        image,
		Cmd:          []string{"start-dev", "--import-realm"},
		ExposedPorts: []string{"8080/tcp"},
		Files: []testcontainers.ContainerFile{{Reader: strings.NewReader(keycloakRealm), ContainerFilePath: "/opt/keycloak/data/import/meadowboard.json",
			FileMode: 0o644}},
		WaitingFor: wait.ForHTTP("/realms/meadowboard/.well-known/openid-configuration").WithPort("8080/tcp").WithStartupTimeout(3 * time.Minute),
	}})
	testcontainers.CleanupContainer(t, kc)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := kc.PortEndpoint(ctx, "8080/tcp", "http")
	if err != nil {
		t.Fatal(err)
	}

	env := newSignInEnv(t)
	// Keycloak checks token times against the real clock.
	env.api.opts.Clock = system.Clock{}
	env.api.opts.OIDCProviders = []OIDCProvider{{ID: testOIDCProvider, Name: "Keycloak", Issuer: endpoint + "/realms/meadowboard",
		ClientID: "meadowboard", ClientSecret: "s3cret"}}
	e := &oidcEnv{signInEnv: env}
	env.setRole(testHumanAccount, "admin")
	wantApplied(t, env.asSession(t, testHumanID, "admin", "inviteMember", map[string]any{"invitation_id": invite1, "email": "kai@example.com", "role": "member"}))

	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar, Timeout: 30 * time.Second, CheckRedirect: func(req *http.Request, _ []*http.Request) error {
		if req.URL.Host == "example.com" {
			return http.ErrUseLastResponse // back at the server under test
		}
		return nil
	}}
	signIn := func(returnTo string) *http.Cookie {
		t.Helper()
		f := e.start(t, "?return_to="+url.QueryEscape(returnTo))
		callback := keycloakLogin(t, browser, f.authorize.String())
		rec := e.get(callback.RequestURI(), f.browser)
		wantRedirect(t, rec, returnTo)
		c := sessionCookieFrom(rec)
		if c == nil {
			t.Fatalf("no session: %v", rec.Result().Cookies())
		}
		return c
	}

	// The first sign-in accepts Kai's invitation; the second finds the
	// account by its subject. Keycloak keeps its own session, so the
	// second sign-in asks for no password.
	first := signIn("/welcome")
	second := signIn("/items")
	for _, c := range []*http.Cookie{first, second} {
		if rec := e.get("/v1/me", c); rec.Code != http.StatusOK {
			t.Fatalf("me = %d %s", rec.Code, rec.Body)
		}
	}
	if creds := fakeOIDC[env.accounts]; len(creds) != 1 || creds[0].AccountID != env.accounts.accounts["kai@example.com"].ID {
		t.Fatalf("credentials = %+v", creds)
	}
}

// keycloakLogin opens the authorization URL, submits Kai's password if
// Keycloak asks for it, and returns the URL Keycloak redirects back to.
func keycloakLogin(t *testing.T, browser *http.Client, authorize string) *url.URL {
	t.Helper()
	res, err := browser.Get(authorize)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode == http.StatusOK {
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		m := loginFormAction.FindSubmatch(body)
		if m == nil {
			t.Fatalf("no login form: %.500s", body)
		}
		res, err = browser.PostForm(html.UnescapeString(string(m[1])), url.Values{"username": {"kai"}, "password": {"kai-password"}, "credentialId": {""}})
		if err != nil && !errors.Is(err, http.ErrUseLastResponse) {
			t.Fatal(err)
		}
	}
	defer func() { _ = res.Body.Close() }()
	loc, err := res.Location()
	if res.StatusCode != http.StatusFound || err != nil || loc.Host != "example.com" {
		body, _ := io.ReadAll(res.Body)
		t.Fatalf("keycloak answered %d %v: %.500s", res.StatusCode, loc, body)
	}
	return loc
}
