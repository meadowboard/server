package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/events"
)

func (e *appsEnv) update(t *testing.T, appID, body string) (*httptest.ResponseRecorder, appJSON) {
	t.Helper()
	rec := e.session(t, "admin", http.MethodPost, "/v1/apps/"+appID+"/update", body)
	var out appJSON
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func (e *appsEnv) app(t *testing.T, appID string) appJSON {
	t.Helper()
	rec := e.get("/v1/apps/"+appID, "Bearer "+e.agent)
	var out appJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("get app = %d %s", rec.Code, rec.Body)
	}
	return out
}

// notesVersion serves the notes app's manifest with a version, scopes and
// more fields.
func (e *appsEnv) notesVersion(version, scopes, extra string) {
	m := manifestJSON("org.example.notes", "https://notes.example.org", extra)
	m = strings.Replace(m, `"version":"1.2.0"`, `"version":"`+version+`"`, 1)
	m = strings.Replace(m, `"scopes":["items:read","comments:write","confidential:read"]`, `"scopes":[`+scopes+`]`, 1)
	e.manifests[notesManifestURL] = m
}

func TestAppUpdates_ApplyANewVersion(t *testing.T) {
	env := newAppsEnv(t)
	notes := env.install(t, notesManifestURL, "items:read", "comments:write")

	// The same version changes nothing.
	if rec, app := env.update(t, notes.AppID, ""); rec.Code != http.StatusOK || app.Version != "1.2.0" || app.ManifestProblem != nil {
		t.Fatalf("update = %d %s", rec.Code, rec.Body)
	}
	// A version that asks for no new scope is applied, with its webhook.
	env.notesVersion("1.3.0", `"items:read","comments:write","confidential:read"`, `"events":["item.created"],"webhook":{"url":"/hook"}`)
	rec, app := env.update(t, notes.AppID, "")
	if rec.Code != http.StatusOK || app.Version != "1.3.0" || app.Webhook == nil || app.Webhook.URL != "https://notes.example.org/hook" || !app.Webhook.Enabled {
		t.Fatalf("update = %d %s", rec.Code, rec.Body)
	}
	// A version that asks for a new scope waits for an admin.
	env.notesVersion("1.4.0", `"items:read","comments:write","projects:read"`, `"events":["item.created"],"webhook":{"url":"/hook"}`)
	rec, app = env.update(t, notes.AppID, "")
	if rec.Code != http.StatusOK || app.Version != "1.3.0" || app.AvailableUpdate == nil || app.AvailableUpdate.Version != "1.4.0" ||
		strings.Join(app.AvailableUpdate.AddedScopes, ",") != "projects:read" {
		t.Fatalf("update = %d %s", rec.Code, rec.Body)
	}
	wantProblem(t, env.session(t, "admin", http.MethodPost, "/v1/apps/"+notes.AppID+"/update", `{"granted_scopes":["members:read"]}`),
		http.StatusUnprocessableEntity, "app.scope_not_requested")
	wantProblem(t, env.session(t, "member", http.MethodPost, "/v1/apps/"+notes.AppID+"/update", ""), http.StatusForbidden, "permission.denied")
	rec, app = env.update(t, notes.AppID, `{"granted_scopes":["items:read","projects:read"]}`)
	if rec.Code != http.StatusOK || app.Version != "1.4.0" || app.AvailableUpdate != nil || strings.Join(app.GrantedScopes, ",") != "items:read,projects:read" {
		t.Fatalf("update with scopes = %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(env.eventTypes(t, notes.AppID), ","); got != "actor.created,app.installed,app.updated,app.updated,app.scopes_changed" {
		t.Fatalf("events = %s", got)
	}
}

func TestAppUpdates_RemovingAScopeRevokesItsTokens(t *testing.T) {
	env := newAppsEnv(t)
	notes := env.install(t, notesManifestURL, "items:read", "comments:write")
	both, _ := env.appToken(t, notes, "items:read comments:write")
	reader, _ := env.appToken(t, notes, "items:read")

	// The new version no longer asks for comments:write.
	env.notesVersion("2.0.0", `"items:read"`, "")
	rec, app := env.update(t, notes.AppID, "")
	if rec.Code != http.StatusOK || strings.Join(app.GrantedScopes, ",") != "items:read" {
		t.Fatalf("update = %d %s", rec.Code, rec.Body)
	}
	if rec := env.get("/v1/me", "Bearer "+both); rec.Code != http.StatusUnauthorized {
		t.Fatalf("token with the removed scope = %d", rec.Code)
	}
	if rec := env.get("/v1/me", "Bearer "+reader); rec.Code != http.StatusOK {
		t.Fatalf("token without it = %d", rec.Code)
	}
	// An admin removes every scope.
	if rec, app := env.update(t, notes.AppID, `{"granted_scopes":[]}`); rec.Code != http.StatusOK || len(app.GrantedScopes) != 0 {
		t.Fatalf("no scopes = %d %s", rec.Code, rec.Body)
	}
	if rec := env.get("/v1/me", "Bearer "+reader); rec.Code != http.StatusUnauthorized {
		t.Fatalf("token after removing every scope = %d", rec.Code)
	}
}

func TestAppUpdates_ManifestProblems(t *testing.T) {
	env := newAppsEnv(t)
	files := env.install(t, filesManifestURL, "items:read")
	saved := env.manifests[filesManifestURL]

	delete(env.manifests, filesManifestURL)
	wantProblem(t, env.session(t, "admin", http.MethodPost, "/v1/apps/"+files.AppID+"/update", ""), http.StatusUnprocessableEntity, "app.manifest_unreachable")
	if app := env.app(t, files.AppID); app.ManifestProblem == nil || *app.ManifestProblem != "app.manifest_unreachable" || app.Version != "1.2.0" {
		t.Fatalf("app = %+v", app)
	}
	// Scopes can still change within the installed manifest.
	if rec, app := env.update(t, files.AppID, `{"granted_scopes":["items:read","comments:write"]}`); rec.Code != http.StatusOK ||
		strings.Join(app.GrantedScopes, ",") != "comments:write,items:read" {
		t.Fatalf("scopes without a manifest = %d %s", rec.Code, rec.Body)
	}

	// A new version may not rename its tools.
	env.manifests[filesManifestURL] = strings.Replace(strings.Replace(saved, `"version":"1.2.0"`, `"version":"1.3.0"`, 1), `"mcp_tool_prefix":"files"`, `"mcp_tool_prefix":"docs"`, 1)
	wantProblem(t, env.session(t, "admin", http.MethodPost, "/v1/apps/"+files.AppID+"/update", ""), http.StatusUnprocessableEntity, "app.tool_prefix_changed")
	if app := env.app(t, files.AppID); app.Version != "1.2.0" || app.ManifestProblem == nil || *app.ManifestProblem != "app.tool_prefix_changed" {
		t.Fatalf("app = %+v", app)
	}
	// A manifest that is current again clears the problem.
	env.manifests[filesManifestURL] = saved
	if rec, app := env.update(t, files.AppID, ""); rec.Code != http.StatusOK || app.ManifestProblem != nil {
		t.Fatalf("update = %d %s", rec.Code, rec.Body)
	}
}

func TestAppUpdates_DailyRefresh(t *testing.T) {
	env := newAppsEnv(t)
	notes := env.install(t, notesManifestURL, "items:read")
	env.notesVersion("1.3.0", `"items:read"`, "")
	refresher := &events.AppRefresher{Updater: env.api.appUpdater(), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := refresher.RefreshWorkspace(t.Context(), env.db); err != nil {
		t.Fatal(err)
	}
	if app := env.app(t, notes.AppID); app.Version != "1.3.0" {
		t.Fatalf("app = %+v", app)
	}
	events, _, err := env.db.VisibleEventsAfter(t.Context(), ownerViewer(env), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	last := events[len(events)-1]
	if last.Type != "app.updated" || last.ActorID != notes.AppID {
		t.Fatalf("last event = %s by %s", last.Type, last.ActorID)
	}
}
