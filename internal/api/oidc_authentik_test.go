package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	mobynetwork "github.com/moby/moby/api/types/network"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/meadowboard/server/internal/system"
)

// authentikToken is the bootstrap API token of the test instance.
const authentikToken = "meadowboard-test-token"

// TestOIDC_Authentik links an Authentik account and signs in with it. It
// runs when MB_TEST_AUTHENTIK_IMAGE names the image, for example
// ghcr.io/goauthentik/server:2026.11.0.
func TestOIDC_Authentik(t *testing.T) {
	image := os.Getenv("MB_TEST_AUTHENTIK_IMAGE")
	if image == "" || testing.Short() {
		t.Skip("set MB_TEST_AUTHENTIK_IMAGE to test against Authentik")
	}
	base := startAuthentik(t, image)
	ak := &authentikAPI{t: t, base: base}
	issuer := ak.configure()

	env := newSignInEnv(t)
	// Authentik checks token times against the real clock.
	env.api.opts.Clock = system.Clock{}
	env.api.opts.Log = slog.New(slog.NewTextHandler(t.Output(), nil))
	env.api.opts.OIDCProviders = []OIDCProvider{{ID: testOIDCProvider, Name: "Authentik", Issuer: issuer, ClientID: "meadowboard", ClientSecret: "s3cret"}}
	e := &oidcEnv{signInEnv: env}

	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}

	// Ada links her Authentik account, then signs in with it.
	session := sessionCookieOf(env.signIn(t, "ada@example.org"))
	f := e.start(t, "?link=true&return_to=/settings", session)
	callback := authentikLogin(t, browser, base, f.authorize.String())
	t.Logf("authentik redirected to %s", callback)
	wantRedirect(t, e.get(callback.RequestURI(), f.browser, session), "/settings")

	f = e.start(t, "?return_to=/items")
	callback = authentikLogin(t, browser, base, f.authorize.String())
	rec := e.get(callback.RequestURI(), f.browser)
	wantRedirect(t, rec, "/items")
	c := sessionCookieFrom(rec)
	if c == nil {
		t.Fatalf("no session: %v", rec.Result().Cookies())
	}
	if rec := e.get("/v1/me", c); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), testHumanID) {
		t.Fatalf("me = %d %s", rec.Code, rec.Body)
	}
}

// startAuthentik runs PostgreSQL, the Authentik server and its worker, and
// returns the server's base URL once its default flows exist.
func startAuthentik(t *testing.T, image string) string {
	t.Helper()
	ctx := t.Context()
	nw, err := network.New(ctx)
	if err != nil {
		t.Fatal(err)
	}
	testcontainers.CleanupNetwork(t, nw)
	start := func(req testcontainers.ContainerRequest) testcontainers.Container {
		t.Helper()
		req.Networks = []string{nw.Name}
		c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{ContainerRequest: req, Started: true})
		testcontainers.CleanupContainer(t, c)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	start(testcontainers.ContainerRequest{
		Image:          "postgres:18",
		Env:            map[string]string{"POSTGRES_USER": "authentik", "POSTGRES_PASSWORD": "authentik", "POSTGRES_DB": "authentik"},
		NetworkAliases: map[string][]string{nw.Name: {"postgresql"}},
		WaitingFor:     wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(time.Minute),
	})
	// Authentik needs to know its own URL, so the server gets a host port
	// picked before it starts.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	_ = l.Close()
	base := "http://127.0.0.1:" + port
	env := map[string]string{
		"AUTHENTIK_WEB__BASE_URL":    base,
		"AUTHENTIK_POSTGRESQL__HOST": "postgresql", "AUTHENTIK_POSTGRESQL__USER": "authentik", "AUTHENTIK_POSTGRESQL__PASSWORD": "authentik",
		"AUTHENTIK_POSTGRESQL__NAME": "authentik", "AUTHENTIK_SECRET_KEY": "meadowboard-test-secret-key-0123456789abcdef",
		"AUTHENTIK_BOOTSTRAP_PASSWORD": "meadowboard-admin", "AUTHENTIK_BOOTSTRAP_TOKEN": authentikToken, "AUTHENTIK_BOOTSTRAP_EMAIL": "admin@example.org",
		"AUTHENTIK_ERROR_REPORTING__ENABLED": "false", "AUTHENTIK_DISABLE_UPDATE_CHECK": "true", "AUTHENTIK_DISABLE_STARTUP_ANALYTICS": "true",
	}
	server := start(testcontainers.ContainerRequest{
		Image: image, Cmd: []string{"server"}, Env: env, ExposedPorts: []string{"9000/tcp"},
		HostConfigModifier: func(hc *container.HostConfig) {
			hc.PortBindings = mobynetwork.PortMap{mobynetwork.MustParsePort("9000/tcp"): {{HostIP: netip.MustParseAddr("127.0.0.1"), HostPort: port}}}
		},
		WaitingFor: wait.ForHTTP("/-/health/ready/").WithPort("9000/tcp").WithStartupTimeout(5 * time.Minute),
	})
	worker := start(testcontainers.ContainerRequest{Image: image, Cmd: []string{"worker"}, Env: env})

	// The worker applies the default blueprints: flows, scope mappings,
	// the signing certificate and the bootstrap token.
	ak := &authentikAPI{t: t, base: base}
	deadline := time.Now().Add(5 * time.Minute)
	for {
		ready, why := ak.ready(ctx)
		if ready {
			return base
		}
		if time.Now().After(deadline) {
			for name, c := range map[string]testcontainers.Container{"server": server, "worker": worker} {
				if logs, err := c.Logs(ctx); err == nil {
					raw, _ := io.ReadAll(logs)
					var errs []string
					for line := range strings.Lines(string(raw)) {
						if strings.Contains(line, `"level": "error"`) || strings.Contains(line, `"level":"error"`) ||
							strings.Contains(line, "Traceback") || strings.Contains(line, "Error") {
							errs = append(errs, line)
						}
					}
					t.Logf("authentik %s errors:\n%s", name, strings.Join(errs[:min(len(errs), 40)], ""))
				}
			}
			t.Fatalf("authentik did not get ready: %s", why)
		}
		time.Sleep(3 * time.Second)
	}
}

type authentikAPI struct {
	t    *testing.T
	base string
}

// call sends a request to the API with the bootstrap token.
func (ak *authentikAPI) call(ctx context.Context, method, path string, in, out any) (int, error) {
	var body io.Reader
	if in != nil {
		raw, _ := json.Marshal(in)
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, ak.base+"/api/v3"+path, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+authentikToken)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		return res.StatusCode, fmt.Errorf("%s %s = %d: %.500s", method, path, res.StatusCode, raw)
	}
	if out != nil {
		return res.StatusCode, json.Unmarshal(raw, out)
	}
	return res.StatusCode, nil
}

func (ak *authentikAPI) must(method, path string, in, out any) {
	ak.t.Helper()
	if _, err := ak.call(ak.t.Context(), method, path, in, out); err != nil {
		ak.t.Fatal(err)
	}
}

type akList struct {
	Results []struct {
		PK      any    `json:"pk"`
		Name    string `json:"name"`
		Slug    string `json:"slug"`
		Managed string `json:"managed"`
	} `json:"results"`
}

// first returns the pk of the first result, or nil.
func (l akList) first() any {
	if len(l.Results) == 0 {
		return nil
	}
	return l.Results[0].PK
}

var authentikFlows = []string{"default-authentication-flow", "default-provider-authorization-implicit-consent", "default-provider-invalidation-flow"}

func (ak *authentikAPI) ready(ctx context.Context) (bool, string) {
	for _, slug := range authentikFlows {
		var l akList
		if _, err := ak.call(ctx, http.MethodGet, "/flows/instances/?slug="+slug, nil, &l); err != nil || l.first() == nil {
			return false, fmt.Sprintf("flow %s: %v", slug, err)
		}
	}
	var keys akList
	if _, err := ak.call(ctx, http.MethodGet, "/crypto/certificatekeypairs/?has_key=true", nil, &keys); err != nil || keys.first() == nil {
		return false, fmt.Sprintf("signing key: %v", err)
	}
	var maps akList
	if _, err := ak.call(ctx, http.MethodGet, "/propertymappings/provider/scope/", nil, &maps); err != nil || len(maps.Results) < 3 {
		return false, fmt.Sprintf("scope mappings: %v", err)
	}
	return true, ""
}

// configure creates the OAuth2 provider, its application and Ada, and
// returns the provider's issuer.
func (ak *authentikAPI) configure() string {
	ak.t.Helper()
	flow := func(slug string) any {
		var l akList
		ak.must(http.MethodGet, "/flows/instances/?slug="+slug, nil, &l)
		return l.first()
	}
	var keys, maps akList
	ak.must(http.MethodGet, "/crypto/certificatekeypairs/?has_key=true", nil, &keys)
	ak.must(http.MethodGet, "/propertymappings/provider/scope/", nil, &maps)
	var scopes []any
	for _, m := range maps.Results {
		switch m.Managed {
		case "goauthentik.io/providers/oauth2/scope-openid", "goauthentik.io/providers/oauth2/scope-email", "goauthentik.io/providers/oauth2/scope-profile":
			scopes = append(scopes, m.PK)
		}
	}
	var provider struct {
		PK any `json:"pk"`
	}
	ak.must(http.MethodPost, "/providers/oauth2/", map[string]any{
		"name": "Meadowboard", "authorization_flow": flow("default-provider-authorization-implicit-consent"),
		"invalidation_flow": flow("default-provider-invalidation-flow"), "client_type": "confidential", "client_id": "meadowboard",
		"client_secret": "s3cret", "signing_key": keys.first(), "property_mappings": scopes,
		"grant_types":   []string{"authorization_code", "refresh_token"},
		"redirect_uris": []map[string]string{{"matching_mode": "strict", "url": "https://example.com/v1/auth/oidc/callback"}},
	}, &provider)
	ak.must(http.MethodPost, "/core/applications/", map[string]any{"name": "Meadowboard", "slug": "meadowboard", "provider": provider.PK}, nil)
	var user struct {
		PK any `json:"pk"`
	}
	ak.must(http.MethodPost, "/core/users/", map[string]any{"username": "ada", "name": "Ada", "email": "ada@example.org", "is_active": true, "path": "users"}, &user)
	ak.must(http.MethodPost, fmt.Sprintf("/core/users/%v/set_password/", user.PK), map[string]any{"password": "ada-password"}, nil)
	return ak.base + "/application/o/meadowboard/"
}

// authentikLogin follows the authorization URL through Authentik's flows,
// answering them as Ada, and returns the URL Authentik redirects back to.
func authentikLogin(t *testing.T, browser *http.Client, base, authorize string) *url.URL {
	t.Helper()
	next := authorize
	for range 20 {
		u, err := url.Parse(next)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("authentik hop: %s", next)
		if u.Host == "example.com" {
			return u
		}
		if !u.IsAbs() {
			u = mustParse(t, base).ResolveReference(u)
		}
		if slug, ok := strings.CutPrefix(u.Path, "/if/flow/"); ok {
			next = runAuthentikFlow(t, browser, base, strings.Trim(slug, "/"), u.RawQuery)
			continue
		}
		res, err := browser.Get(u.String())
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if res.StatusCode < 300 || res.StatusCode >= 400 {
			t.Fatalf("GET %s = %d: %.500s", u, res.StatusCode, body)
		}
		next = res.Header.Get("Location")
	}
	t.Fatal("too many redirects")
	return nil
}

func mustParse(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// runAuthentikFlow drives a flow through the flow executor API and
// returns where the flow redirects to.
func runAuthentikFlow(t *testing.T, browser *http.Client, base, slug, query string) string {
	t.Helper()
	endpoint := base + "/api/v3/flows/executor/" + slug + "/?query=" + url.QueryEscape(query)
	var do func(method, target string, in any) map[string]any
	do = func(method, target string, in any) map[string]any {
		t.Helper()
		var body io.Reader
		if in != nil {
			raw, _ := json.Marshal(in)
			body = bytes.NewReader(raw)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, target, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		for _, c := range browser.Jar.Cookies(req.URL) {
			if c.Name == "authentik_csrf" {
				req.Header.Set("X-authentik-CSRF", c.Value)
			}
		}
		res, err := browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		raw, _ := io.ReadAll(res.Body)
		if res.StatusCode == http.StatusFound {
			// An answer redirects to the executor for the next challenge.
			loc, err := res.Location()
			if err != nil {
				t.Fatal(err)
			}
			return do(http.MethodGet, loc.String(), nil)
		}
		var out map[string]any
		if res.StatusCode != http.StatusOK || json.Unmarshal(raw, &out) != nil {
			t.Fatalf("%s %s = %d: %.800s", method, target, res.StatusCode, raw)
		}
		return out
	}
	challenge := do(http.MethodGet, endpoint, nil)
	for range 10 {
		switch component, _ := challenge["component"].(string); component {
		case "xak-flow-redirect":
			to, _ := challenge["to"].(string)
			return to
		case "ak-stage-identification":
			answer := map[string]any{"component": component, "uid_field": "ada"}
			if challenge["password_fields"] == true {
				answer["password"] = "ada-password"
			}
			challenge = do(http.MethodPost, endpoint, answer)
		case "ak-stage-password":
			challenge = do(http.MethodPost, endpoint, map[string]any{"component": component, "password": "ada-password"})
		case "ak-stage-consent":
			challenge = do(http.MethodPost, endpoint, map[string]any{"component": component, "token": challenge["token"]})
		default:
			raw, _ := json.Marshal(challenge)
			t.Fatalf("flow %s: unexpected challenge %.800s", slug, raw)
		}
	}
	t.Fatalf("flow %s did not finish", slug)
	return ""
}
