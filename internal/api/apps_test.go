package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/appmanifest"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/webhooks"
)

// fakeManifests serves manifests from memory.
type fakeManifests map[string]string

func (f fakeManifests) Fetch(_ context.Context, u string) ([]byte, error) {
	m, ok := f[u]
	if !ok {
		return nil, appmanifest.ErrUnreachable
	}
	return []byte(m), nil
}

const (
	filesManifestURL = "https://files.example.com/meadowboard.json"
	notesManifestURL = "https://notes.example.org/manifest.json"
)

func manifestJSON(id, baseURL string, extra string) string {
	m := `{"manifest_version":1,"id":"` + id + `","name_key":"app.name","publisher":{"name":"Example","url":"https://example.com","contact":"apps@example.com"},
		"version":"1.2.0","license":"Apache-2.0","base_url":"` + baseURL + `","locales":["en","de"],"scopes":["items:read","comments:write","confidential:read"]`
	if extra != "" {
		m += "," + extra
	}
	return m + "}"
}

type appsEnv struct {
	*providersEnv
	manifests fakeManifests
}

func newAppsEnv(t *testing.T) *appsEnv {
	t.Helper()
	env := &appsEnv{providersEnv: newProvidersEnv(t), manifests: fakeManifests{
		filesManifestURL: manifestJSON("com.example.files", "https://files.example.com",
			`"events":["item.created"],"webhook":{"url":"/hooks/meadowboard"},"mcp_tool_prefix":"files",
			"mcp_tools":[{"name":"search","description_key":"tools.search","input_schema":{"type":"object"},"endpoint":"/mcp/search"}]`),
		notesManifestURL: manifestJSON("org.example.notes", "https://notes.example.org", ""),
	}}
	env.api.opts.AppManifests = env.manifests
	return env
}

// session calls an app handler as the test human with a session and a
// workspace role.
func (e *appsEnv) session(t *testing.T, role, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	actor, err := e.db.GetActor(t.Context(), testHumanID)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	parts := strings.Split(strings.TrimPrefix(path, "/v1/apps"), "/")
	if len(parts) > 1 {
		req.SetPathValue("appId", parts[1])
	}
	ctx := context.WithValue(req.Context(), workspaceKey{}, Workspace{ID: testWorkspaceID, DB: e.db})
	ctx = context.WithValue(ctx, principalKey{}, Principal{Actor: actor, OnBehalfOfID: testHumanID, Role: role, AllScopes: true})
	var handler http.HandlerFunc
	switch {
	case method == http.MethodPost && path == "/v1/apps":
		handler = e.api.installApp
	case path == "/v1/apps/manifest-preview":
		handler = e.api.previewAppManifest
	case method == http.MethodDelete:
		handler = e.api.uninstallApp
	case strings.HasSuffix(path, "/webhook/secret"):
		handler = e.api.rotateWebhookSecret
	case strings.HasSuffix(path, "/webhook/enable"):
		handler = e.api.enableWebhook
	case strings.HasSuffix(path, "/update"):
		handler = e.api.updateApp
	default:
		t.Fatalf("no handler for %s %s", method, path)
	}
	rec := httptest.NewRecorder()
	handler(rec, req.WithContext(ctx))
	return rec
}

func (e *appsEnv) install(t *testing.T, manifestURL string, scopes ...string) appInstallationJSON {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"manifest_url": manifestURL, "granted_scopes": append([]string{}, scopes...)})
	rec := e.session(t, "admin", http.MethodPost, "/v1/apps", string(body))
	if rec.Code != http.StatusCreated {
		t.Fatalf("install = %d %s", rec.Code, rec.Body)
	}
	var out appInstallationJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// appToken gets an app token with the client credentials grant.
func (e *appsEnv) appToken(t *testing.T, inst appInstallationJSON, scope string) (string, *httptest.ResponseRecorder) {
	t.Helper()
	form := url.Values{"grant_type": {"client_credentials"}}
	if scope != "" {
		form.Set("scope", scope)
	}
	rec := e.postToken(form, inst.OAuthClient.ClientID, inst.OAuthClient.ClientSecret)
	var tok tokenResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &tok)
	return tok.AccessToken, rec
}

func (e *appsEnv) post(t *testing.T, token, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	return rec
}

func (e *appsEnv) eventTypes(t *testing.T, subjectID string) []string {
	t.Helper()
	events, _, err := e.db.VisibleEventsAfter(t.Context(), ownerViewer(e), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, ev := range events {
		if ev.Subject.ID == subjectID {
			types = append(types, ev.Type)
		}
	}
	return types
}

func ownerViewer(e *appsEnv) store.Viewer {
	return store.Viewer{ActorID: testHumanID, PrincipalID: testHumanID, Role: "owner", AllScopes: true, Now: e.clock.Now()}
}

var signingSecretPattern = regexp.MustCompile(`^whsec_[A-Za-z0-9+/]{43}=$`)

func TestApps_InstallListAndUseItsClient(t *testing.T) {
	env := newAppsEnv(t)

	files := env.install(t, filesManifestURL, "items:read", "comments:write")
	if !signingSecretPattern.MatchString(files.WebhookSecret.Secret) || files.WebhookSecret.PreviousSecretExpiresAt != nil ||
		!strings.HasPrefix(files.OAuthClient.ClientSecret, "mbcs_") || !isUUID(files.AppID) {
		t.Fatalf("installation = %+v", files)
	}
	if got := strings.Join(env.eventTypes(t, files.AppID), ","); got != "actor.created,app.installed" {
		t.Fatalf("events = %s", got)
	}

	// Every member sees the installed apps.
	rec := env.get("/v1/apps", "Bearer "+env.agent)
	var list struct {
		Apps []appJSON `json:"apps"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK || len(list.Apps) != 1 {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	got := list.Apps[0]
	if got.ID != files.AppID || got.ManifestID != "com.example.files" || got.Version != "1.2.0" || got.ManifestURL != filesManifestURL ||
		strings.Join(got.GrantedScopes, ",") != "comments:write,items:read" || got.Webhook == nil ||
		got.Webhook.URL != "https://files.example.com/hooks/meadowboard" || !got.Webhook.Enabled || got.AvailableUpdate != nil {
		t.Fatalf("app = %+v", got)
	}
	if rec := env.get("/v1/apps/"+files.AppID, "Bearer "+env.agent); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"manifest_id":"com.example.files"`) {
		t.Fatalf("get = %d %s", rec.Code, rec.Body)
	}
	if rec := env.get("/v1/apps/"+testAgentID, "Bearer "+env.agent); rec.Code != http.StatusNotFound {
		t.Fatalf("get an agent = %d %s", rec.Code, rec.Body)
	}

	// The app's client gets tokens that act for the app itself, with at
	// most its granted scopes.
	token, rec := env.appToken(t, files, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"scope":"comments:write items:read"`) {
		t.Fatalf("token = %d %s", rec.Code, rec.Body)
	}
	if rec := env.get("/v1/me", "Bearer "+token); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), files.AppID) {
		t.Fatalf("me = %d %s", rec.Code, rec.Body)
	}
	if _, rec := env.appToken(t, files, "confidential:read"); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_scope") {
		t.Fatalf("ungranted scope = %d %s", rec.Code, rec.Body)
	}
}

func TestApps_InstallIsRefused(t *testing.T) {
	env := newAppsEnv(t)
	env.manifests["https://bad.example.com/m.json"] = manifestJSON("com.example.bad", "https://bad.example.com", `"events":["item.created"]`)
	env.manifests["https://elsewhere.example.com/m.json"] = manifestJSON("com.example.elsewhere", "https://other.example.com", "")
	env.manifests["https://http.example.com/m.json"] = manifestJSON("com.example.plain", "https://http.example.com", `"webhook":{"url":"http://http.example.com/hook"}`)
	env.manifests["https://clash.example.com/m.json"] = manifestJSON("com.example.clash", "https://clash.example.com", `"mcp_tool_prefix":"files"`)
	install := func(role, manifestURL string, scopes ...string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"manifest_url": manifestURL, "granted_scopes": append([]string{}, scopes...)})
		return env.session(t, role, http.MethodPost, "/v1/apps", string(body))
	}
	wantProblem(t, install("member", filesManifestURL), http.StatusForbidden, "permission.denied")
	wantProblem(t, install("admin", "https://gone.example.com/m.json"), http.StatusUnprocessableEntity, "app.manifest_unreachable")
	// events without a webhook, base_url on another host than the
	// manifest, a webhook that isn't https.
	for u, detail := range map[string]string{"https://bad.example.com/m.json": "", "https://elsewhere.example.com/m.json": "/base_url",
		"https://http.example.com/m.json": "/webhook/url"} {
		rec := install("admin", u)
		wantProblem(t, rec, http.StatusUnprocessableEntity, "app.manifest_invalid")
		if detail != "" && !strings.Contains(rec.Body.String(), `"detail":"`+detail+`"`) {
			t.Fatalf("%s: %s, want detail %s", u, rec.Body, detail)
		}
	}
	wantProblem(t, install("admin", notesManifestURL, "projects:write"), http.StatusUnprocessableEntity, "app.scope_not_requested")
	if rec := install("admin", notesManifestURL, "items:nonsense"); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown scope = %d %s", rec.Code, rec.Body)
	}

	env.install(t, filesManifestURL)
	wantProblem(t, install("admin", filesManifestURL), http.StatusConflict, "app.already_installed")
	wantProblem(t, install("admin", "https://clash.example.com/m.json"), http.StatusConflict, "app.tool_prefix_taken")

	env.api.opts.SecretKey = nil
	wantProblem(t, install("admin", notesManifestURL), http.StatusUnprocessableEntity, "app.secret_key_missing")
}

func TestApps_RotateTheSigningSecret(t *testing.T) {
	env := newAppsEnv(t)
	files := env.install(t, filesManifestURL, "items:read")
	notes := env.install(t, notesManifestURL)
	token, _ := env.appToken(t, files, "")
	notesToken, _ := env.appToken(t, notes, "")

	// The app rotates its own secret; the previous one stays valid for a
	// day by default.
	rec := env.post(t, token, "/v1/apps/"+files.AppID+"/webhook/secret", "")
	var s webhookSecretJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil || rec.Code != http.StatusOK || !signingSecretPattern.MatchString(s.Secret) ||
		s.Secret == files.WebhookSecret.Secret || s.PreviousSecretExpiresAt == nil || !s.PreviousSecretExpiresAt.Equal(env.clock.Now().Add(24*time.Hour)) {
		t.Fatalf("rotate = %d %s", rec.Code, rec.Body)
	}
	app, err := env.db.GetInstalledApp(t.Context(), files.AppID)
	if err != nil || app.PreviousSecretRef == nil {
		t.Fatalf("app = %+v, %v", app, err)
	}
	if plain, err := env.api.opts.SecretKey.Open(*app.SigningSecretRef, webhooks.SecretPurpose(testWorkspaceID, files.AppID)); err != nil || plain != s.Secret {
		t.Fatalf("stored secret = %q, %v", plain, err)
	}
	if plain, err := env.api.opts.SecretKey.Open(*app.PreviousSecretRef, webhooks.SecretPurpose(testWorkspaceID, files.AppID)); err != nil || plain != files.WebhookSecret.Secret {
		t.Fatalf("previous secret = %q, %v", plain, err)
	}

	// An admin revokes the old secret at once.
	rec = env.session(t, "admin", http.MethodPost, "/v1/apps/"+files.AppID+"/webhook/secret", `{"previous_secret_ttl_seconds":0}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"previous_secret_expires_at":null`) {
		t.Fatalf("rotate with ttl 0 = %d %s", rec.Code, rec.Body)
	}
	if app, _ := env.db.GetInstalledApp(t.Context(), files.AppID); app.PreviousSecretRef != nil {
		t.Fatal("the previous secret survived a rotation with ttl 0")
	}
	if got := strings.Join(env.eventTypes(t, files.AppID), ","); got != "actor.created,app.installed,token.issued,app.webhook_secret_rotated,app.webhook_secret_rotated" {
		t.Fatalf("events = %s", got)
	}

	// Nobody else may.
	wantProblem(t, env.post(t, notesToken, "/v1/apps/"+files.AppID+"/webhook/secret", ""), http.StatusForbidden, "permission.denied")
	wantProblem(t, env.post(t, env.agent, "/v1/apps/"+files.AppID+"/webhook/secret", ""), http.StatusForbidden, "permission.denied")
	wantProblem(t, env.session(t, "member", http.MethodPost, "/v1/apps/"+files.AppID+"/webhook/secret", ""), http.StatusForbidden, "permission.denied")
	if rec := env.session(t, "admin", http.MethodPost, "/v1/apps/"+files.AppID+"/webhook/secret", `{"previous_secret_ttl_seconds":604801}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("ttl too long = %d %s", rec.Code, rec.Body)
	}
	wantProblem(t, env.session(t, "admin", http.MethodPost, "/v1/apps/"+testAgentID+"/webhook/secret", ""), http.StatusNotFound, "app.not_found")
}

func TestApps_EnableTheWebhook(t *testing.T) {
	env := newAppsEnv(t)
	files := env.install(t, filesManifestURL)
	notes := env.install(t, notesManifestURL)

	// Enabling an enabled subscription does nothing.
	if rec := env.session(t, "admin", http.MethodPost, "/v1/apps/"+files.AppID+"/webhook/enable", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("enable = %d %s", rec.Code, rec.Body)
	}
	// A disabled one is enabled again, by the app itself.
	if err := env.db.InTx(t.Context(), func(tx *store.Tx) error {
		_, err := tx.DisableWebhook(t.Context(), files.AppID, "gone", env.clock.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	token, _ := env.appToken(t, files, "")
	if rec := env.post(t, token, "/v1/apps/"+files.AppID+"/webhook/enable", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("enable = %d %s", rec.Code, rec.Body)
	}
	if app, _ := env.db.GetInstalledApp(t.Context(), files.AppID); app.Webhook == nil || !app.Webhook.Enabled || app.Webhook.DisabledReason != nil {
		t.Fatalf("webhook = %+v", app.Webhook)
	}
	if got := strings.Join(env.eventTypes(t, files.AppID), ","); got != "actor.created,app.installed,token.issued,app.webhook_enabled" {
		t.Fatalf("events = %s", got)
	}
	wantProblem(t, env.session(t, "admin", http.MethodPost, "/v1/apps/"+notes.AppID+"/webhook/enable", ""), http.StatusNotFound, "app.no_webhook")
}

func TestApps_UninstallAndInstallAgain(t *testing.T) {
	env := newAppsEnv(t)
	files := env.install(t, filesManifestURL, "items:read")
	token, _ := env.appToken(t, files, "")

	wantProblem(t, env.session(t, "member", http.MethodDelete, "/v1/apps/"+files.AppID, ""), http.StatusForbidden, "permission.denied")
	if rec := env.session(t, "owner", http.MethodDelete, "/v1/apps/"+files.AppID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("uninstall = %d %s", rec.Code, rec.Body)
	}
	wantProblem(t, env.session(t, "owner", http.MethodDelete, "/v1/apps/"+files.AppID, ""), http.StatusNotFound, "app.not_found")
	if got := strings.Join(env.eventTypes(t, files.AppID), ","); got != "actor.created,app.installed,token.issued,app.uninstalled,actor.disabled,token.revoked" {
		t.Fatalf("events = %s", got)
	}
	// Its token, client and listing are gone.
	if rec := env.get("/v1/me", "Bearer "+token); rec.Code != http.StatusUnauthorized {
		t.Fatalf("me with the app's token = %d", rec.Code)
	}
	if _, rec := env.appToken(t, files, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("client credentials after uninstall = %d %s", rec.Code, rec.Body)
	}
	if rec := env.get("/v1/apps/"+files.AppID, "Bearer "+env.agent); rec.Code != http.StatusNotFound {
		t.Fatalf("get = %d", rec.Code)
	}
	if rec := env.get("/v1/apps", "Bearer "+env.agent); !strings.Contains(rec.Body.String(), `"apps":[]`) {
		t.Fatalf("list = %s", rec.Body)
	}

	// Installing it again re-enables the same actor, with new credentials.
	again := env.install(t, filesManifestURL)
	if again.AppID != files.AppID || again.OAuthClient.ClientID == files.OAuthClient.ClientID || again.WebhookSecret.Secret == files.WebhookSecret.Secret {
		t.Fatalf("installed again = %+v", again)
	}
	actor, err := env.db.GetActor(t.Context(), files.AppID)
	if err != nil || actor.Status != "active" || actor.Kind != "app" {
		t.Fatalf("actor = %+v, %v", actor, err)
	}
	if _, rec := env.appToken(t, files, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("the old client works again: %d", rec.Code)
	}
	if token, rec := env.appToken(t, again, ""); rec.Code != http.StatusOK || token == "" || !strings.Contains(rec.Body.String(), `"scope":""`) {
		t.Fatalf("new client = %d %s", rec.Code, rec.Body)
	}
}

func TestApps_PreviewTheManifest(t *testing.T) {
	env := newAppsEnv(t)
	preview := func(role, manifestURL string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"manifest_url": manifestURL})
		return env.session(t, role, http.MethodPost, "/v1/apps/manifest-preview", string(body))
	}
	type previewJSON struct {
		Manifest struct {
			ID      string   `json:"id"`
			Version string   `json:"version"`
			Scopes  []string `json:"scopes"`
		} `json:"manifest"`
		InstalledAppID *string `json:"installed_app_id"`
	}
	read := func(rec *httptest.ResponseRecorder) previewJSON {
		t.Helper()
		var out previewJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("preview = %d %s", rec.Code, rec.Body)
		}
		return out
	}

	got := read(preview("admin", filesManifestURL))
	if got.Manifest.ID != "com.example.files" || got.Manifest.Version != "1.2.0" || len(got.Manifest.Scopes) == 0 || got.InstalledAppID != nil {
		t.Fatalf("preview = %+v", got)
	}
	// Previewing stores nothing.
	if rec := env.get("/v1/apps", "Bearer "+env.agent); !strings.Contains(rec.Body.String(), `"apps":[]`) {
		t.Fatalf("apps after a preview = %s", rec.Body)
	}

	files := env.install(t, filesManifestURL)
	if got := read(preview("admin", filesManifestURL)); got.InstalledAppID == nil || *got.InstalledAppID != files.AppID {
		t.Fatalf("preview of an installed app = %+v", got)
	}

	env.manifests["https://elsewhere.example.com/m.json"] = manifestJSON("com.example.elsewhere", "https://other.example.com", "")
	wantProblem(t, preview("member", filesManifestURL), http.StatusForbidden, "permission.denied")
	wantProblem(t, preview("admin", "https://gone.example.com/m.json"), http.StatusUnprocessableEntity, "app.manifest_unreachable")
	wantProblem(t, preview("admin", "https://elsewhere.example.com/m.json"), http.StatusUnprocessableEntity, "app.manifest_invalid")
	if rec := preview("admin", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("no url = %d %s", rec.Code, rec.Body)
	}
	if rec := env.post(t, env.agent, "/v1/apps/manifest-preview", `{"manifest_url":"`+filesManifestURL+`"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("agent token = %d %s", rec.Code, rec.Body)
	}
}

func TestApps_ListTheirCustomFields(t *testing.T) {
	env := newAppsEnv(t)
	env.manifests[filesManifestURL] = manifestJSON("com.example.files", "https://files.example.com",
		`"custom_fields":[{"key":"storage_path","type":"string","label_key":"fields.path"},
		{"key":"sync","type":"enum","label_key":"fields.sync","options":[{"value":"on","label_key":"fields.sync.on"},{"value":"off","label_key":"fields.sync.off"}]}]`)
	files := env.install(t, filesManifestURL, "items:read")
	notes := env.install(t, notesManifestURL, "items:read")

	rec := env.get("/v1/apps/"+files.AppID, "Bearer "+env.agent)
	var got appJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("get = %d %s", rec.Code, rec.Body)
	}
	want := []appCustomFieldJSON{
		{Key: "storage_path", Type: "string", LabelKey: "fields.path", Label: "storage_path"},
		{Key: "sync", Type: "enum", LabelKey: "fields.sync", Label: "sync", Options: []appCustomFieldOptionJSON{
			{Value: "on", LabelKey: "fields.sync.on", Label: "on"}, {Value: "off", LabelKey: "fields.sync.off", Label: "off"}}},
	}
	gotJSON, _ := json.Marshal(got.CustomFields)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("custom fields = %s, want %s", gotJSON, wantJSON)
	}
	if strings.Contains(rec.Body.String(), `"label":"storage_path","options"`) {
		t.Fatalf("a field that is not an enum has options: %s", rec.Body)
	}

	// An app without custom fields lists none, never null.
	if rec := env.get("/v1/apps/"+notes.AppID, "Bearer "+env.agent); !strings.Contains(rec.Body.String(), `"custom_fields":[]`) {
		t.Fatalf("no custom fields = %d %s", rec.Code, rec.Body)
	}
}

func TestApps_NameAndLabelsFromTheirCatalogues(t *testing.T) {
	env := newAppsEnv(t)
	env.manifests[filesManifestURL] = manifestJSON("com.example.files", "https://files.example.com",
		`"custom_fields":[{"key":"storage_path","type":"string","label_key":"fields.path"},
		{"key":"tier","type":"enum","label_key":"fields.tier","options":[{"value":"hot","label_key":"fields.tier.hot"},{"value":"cold","label_key":"fields.tier.cold"}]}]`)
	env.manifests["https://files.example.com/locales/en.json"] = `{"app.name":"Files","fields.path":"Storage path","fields.tier.hot":"Hot storage"}`
	env.manifests["https://files.example.com/locales/de.json"] = `{"app.name":"Dateien","fields.path":"Speicherort"}`
	files := env.install(t, filesManifestURL, "items:read")

	get := func(acceptLanguage string) appJSON {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/v1/apps/"+files.AppID, nil)
		req.Header.Set("Authorization", "Bearer "+env.agent)
		req.Header.Set("Accept-Language", acceptLanguage)
		rec := httptest.NewRecorder()
		env.api.ServeHTTP(rec, req)
		var out appJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("get = %d %s", rec.Code, rec.Body)
		}
		return out
	}
	labels := func(app appJSON) string {
		var parts []string
		for _, f := range app.CustomFields {
			parts = append(parts, f.Label)
			for _, o := range f.Options {
				parts = append(parts, o.Label)
			}
		}
		return app.Name + ": " + strings.Join(parts, ", ")
	}

	// German where the catalogue has it, then English, then the key or value.
	if got := labels(get("de-DE,de;q=0.9")); got != "Dateien: Speicherort, tier, Hot storage, cold" {
		t.Fatalf("de = %q", got)
	}
	if got := labels(get("cs")); got != "Files: Storage path, tier, Hot storage, cold" {
		t.Fatalf("cs = %q", got)
	}

	// An update fetches the catalogues again; one that fails keeps the
	// last good copy.
	env.manifests["https://files.example.com/locales/en.json"] = `{"app.name":"Files","fields.path":"Path","fields.tier":"Tier"}`
	delete(env.manifests, "https://files.example.com/locales/de.json")
	if rec, _ := env.update(t, files.AppID, ""); rec.Code != http.StatusOK {
		t.Fatalf("update = %d %s", rec.Code, rec.Body)
	}
	if got := labels(get("en")); got != "Files: Path, Tier, hot, cold" {
		t.Fatalf("en after update = %q", got)
	}
	if got := labels(get("de")); got != "Dateien: Speicherort, Tier, hot, cold" {
		t.Fatalf("de after update = %q", got)
	}

	// Without catalogues the app is named by its manifest id.
	notes := env.install(t, notesManifestURL, "items:read")
	if got := env.app(t, notes.AppID).Name; got != "org.example.notes" {
		t.Fatalf("name without catalogues = %q", got)
	}
}

func TestApps_ListTheirUISlots(t *testing.T) {
	env := newAppsEnv(t)
	env.manifests[filesManifestURL] = manifestJSON("com.example.files", "https://files.example.com",
		`"ui":{"item_side_panel":{"mode":"iframe","url":"/ui/panel","allow_same_origin":true},
		"item_actions":[{"id":"attach","label_key":"actions.attach","mode":"iframe","url":"https://cdn.example.com/picker","size":"large"},
		{"id":"sync","label_key":"actions.sync","mode":"declarative","endpoint":"/ui/sync"}],
		"settings_page":{"mode":"declarative","endpoint":"/ui/settings"},
		"attachment_source":{"label_key":"source.label","picker_url":"/ui/picker","allow_same_origin":true}}`)
	env.manifests["https://files.example.com/locales/en.json"] = `{"app.name":"Files","actions.attach":"Attach a file","source.label":"Files"}`
	files := env.install(t, filesManifestURL, "items:read")
	notes := env.install(t, notesManifestURL, "items:read")

	rec := env.get("/v1/apps/"+files.AppID, "Bearer "+env.agent)
	var got struct {
		Locales []string        `json:"locales"`
		UI      json.RawMessage `json:"ui"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("get = %d %s", rec.Code, rec.Body)
	}
	want := `{"item_side_panel":{"mode":"iframe","url":"https://files.example.com/ui/panel","size":"medium","allow_same_origin":true},` +
		`"item_actions":[{"mode":"iframe","url":"https://cdn.example.com/picker","size":"large","allow_same_origin":false,"id":"attach","label_key":"actions.attach","label":"Attach a file"},` +
		`{"mode":"declarative","url":null,"size":"medium","allow_same_origin":false,"id":"sync","label_key":"actions.sync","label":"sync"}],` +
		`"settings_page":{"mode":"declarative","url":null,"size":"medium","allow_same_origin":false},` +
		`"attachment_source":{"label_key":"source.label","label":"Files","picker_url":"https://files.example.com/ui/picker","allow_same_origin":true}}`
	if string(got.UI) != want {
		t.Fatalf("ui = %s\nwant %s", got.UI, want)
	}
	if len(got.Locales) == 0 || got.Locales[0] != "en" {
		t.Fatalf("locales = %v", got.Locales)
	}

	// An app without UI has no slots, never null lists.
	rec = env.get("/v1/apps/"+notes.AppID, "Bearer "+env.agent)
	if !strings.Contains(rec.Body.String(), `"ui":{"item_side_panel":null,"item_actions":[],"settings_page":null,"attachment_source":null}`) {
		t.Fatalf("no ui = %d %s", rec.Code, rec.Body)
	}
}
