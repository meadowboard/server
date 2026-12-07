package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/webhooks"
)

const boardManifestURL = "https://board.example.com/manifest.json"

// fakeAppCalls answers signed app calls from memory and keeps them.
type fakeAppCalls struct {
	calls  []webhooks.Request
	status int
	body   string
	err    error
}

func (f *fakeAppCalls) Send(_ context.Context, req webhooks.Request) (webhooks.Response, error) {
	f.calls = append(f.calls, req)
	if f.err != nil {
		return webhooks.Response{}, f.err
	}
	if int64(len(f.body)) > req.ReadLimit {
		return webhooks.Response{Status: f.status, TooLarge: true}, nil
	}
	return webhooks.Response{Status: f.status, Body: []byte(f.body)}, nil
}

// renderUI asks for an app's declarative UI as the test human.
func (e *appsEnv) renderUI(t *testing.T, sessionID, appID, body string) *httptest.ResponseRecorder {
	t.Helper()
	actor, err := e.db.GetActor(t.Context(), testHumanID)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/apps/"+appID+"/ui", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Language", "de-AT, en;q=0.5")
	req.SetPathValue("appId", appID)
	ctx := context.WithValue(req.Context(), workspaceKey{}, Workspace{ID: testWorkspaceID, DB: e.db})
	ctx = context.WithValue(ctx, principalKey{}, Principal{Actor: actor, OnBehalfOfID: testHumanID, Role: "member", AllScopes: true, SessionID: sessionID})
	rec := httptest.NewRecorder()
	e.api.renderAppUi(rec, req.WithContext(ctx))
	return rec
}

func TestApps_RenderDeclarativeUI(t *testing.T) {
	env := newAppsEnv(t)
	env.manifests[boardManifestURL] = manifestJSON("com.example.board", "https://board.example.com",
		`"ui":{"item_side_panel":{"mode":"declarative","endpoint":"/ui/panel"},
		"item_actions":[{"id":"estimate","label_key":"action.estimate","mode":"declarative","endpoint":"https://board.example.com/ui/estimate"},
			{"id":"open","label_key":"action.open","mode":"iframe","url":"/ui/open"}],
		"settings_page":{"mode":"declarative","endpoint":"/ui/settings"}}`)
	board := env.install(t, boardManifestURL, "items:read")
	files := env.install(t, filesManifestURL, "items:read")
	calls := &fakeAppCalls{status: http.StatusOK,
		body: `{"type":"card","title":"Estimate","onload":"x","children":[{"type":"text","text":"3 points"},{"type":"button","label":"Re-estimate","action":"again"},{"type":"frame"}]}`}
	env.api.opts.AppCalls = calls

	// The item panel: the server posts the context, signed, and answers with the cleaned tree.
	rec := env.renderUI(t, "s1", board.AppID, `{"slot":"item_side_panel","item_id":"`+item1+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("render = %d %s", rec.Code, rec.Body)
	}
	if got := rec.Body.String(); got != `{"tree":{"type":"card","title":"Estimate","children":[{"type":"text","text":"3 points"},{"type":"button","label":"Re-estimate","action":"again"}]}}`+"\n" {
		t.Fatalf("tree = %s", got)
	}
	sent := calls.calls[0]
	var body struct {
		Action  *string        `json:"action"`
		Context map[string]any `json:"context"`
	}
	if err := json.Unmarshal(sent.Body, &body); err != nil {
		t.Fatal(err)
	}
	if sent.URL != "https://board.example.com/ui/panel" || body.Action != nil || body.Context["slot"] != "item_side_panel" ||
		body.Context["item_id"] != item1 || body.Context["project_id"] != newProject || body.Context["actor_id"] != testHumanID ||
		body.Context["action_id"] != nil || body.Context["locale"] != "de" || len(sent.Secrets) != 1 || sent.ID == "" || sent.ReadLimit != 256<<10 {
		t.Fatalf("call = %+v %s", sent, sent.Body)
	}
	if sent.Secrets[0] != board.WebhookSecret.Secret {
		t.Fatal("the call isn't signed with the app's signing secret")
	}

	// A button press goes to the action's own endpoint with the action id.
	if rec := env.renderUI(t, "s1", board.AppID, `{"slot":"item_action","action_id":"estimate","item_id":"`+item1+`","action":"again"}`); rec.Code != http.StatusOK {
		t.Fatalf("action = %d %s", rec.Code, rec.Body)
	}
	sent = calls.calls[1]
	_ = json.Unmarshal(sent.Body, &body)
	if sent.URL != "https://board.example.com/ui/estimate" || body.Action == nil || *body.Action != "again" || body.Context["action_id"] != "estimate" || sent.ID == calls.calls[0].ID {
		t.Fatalf("action call = %+v %s", sent, sent.Body)
	}

	// The settings page has no item.
	if rec := env.renderUI(t, "s1", board.AppID, `{"slot":"settings_page"}`); rec.Code != http.StatusOK {
		t.Fatalf("settings = %d %s", rec.Code, rec.Body)
	}
	_ = json.Unmarshal(calls.calls[2].Body, &body)
	if calls.calls[2].URL != "https://board.example.com/ui/settings" || body.Context["item_id"] != nil || body.Context["project_id"] != nil {
		t.Fatalf("settings call = %s", calls.calls[2].Body)
	}

	for _, tc := range []struct {
		name, session, app, body string
		status                   int
		reason                   string
	}{
		{"no session", "", board.AppID, `{"slot":"settings_page"}`, http.StatusForbidden, "permission.denied"},
		{"unknown slot", "s1", board.AppID, `{"slot":"attachment_source"}`, http.StatusBadRequest, "problem.bad_request"},
		{"item slot without item", "s1", board.AppID, `{"slot":"item_side_panel"}`, http.StatusBadRequest, "problem.bad_request"},
		{"settings with an item", "s1", board.AppID, `{"slot":"settings_page","item_id":"` + item1 + `"}`, http.StatusBadRequest, "problem.bad_request"},
		{"action without action id", "s1", board.AppID, `{"slot":"item_action","item_id":"` + item1 + `"}`, http.StatusBadRequest, "problem.bad_request"},
		{"bad button action", "s1", board.AppID, `{"slot":"settings_page","action":"Not Valid"}`, http.StatusBadRequest, "problem.bad_request"},
		{"unknown property", "s1", board.AppID, `{"slot":"settings_page","endpoint":"https://x"}`, http.StatusBadRequest, "problem.bad_request"},
		{"not an app", "s1", testAgentID, `{"slot":"settings_page"}`, http.StatusNotFound, "app.not_found"},
		{"no such action", "s1", board.AppID, `{"slot":"item_action","action_id":"nope","item_id":"` + item1 + `"}`, http.StatusNotFound, "app.ui_not_found"},
		{"an iframe action", "s1", board.AppID, `{"slot":"item_action","action_id":"open","item_id":"` + item1 + `"}`, http.StatusNotFound, "app.ui_not_found"},
		{"no declarative UI", "s1", files.AppID, `{"slot":"settings_page"}`, http.StatusNotFound, "app.ui_not_found"},
		{"unknown item", "s1", board.AppID, `{"slot":"item_side_panel","item_id":"0193a5e0-0000-7000-8000-00000000ffff"}`, http.StatusNotFound, "item.not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(calls.calls)
			assertProblem(t, env.renderUI(t, tc.session, tc.app, tc.body), tc.status, tc.reason)
			if len(calls.calls) != before {
				t.Fatal("the app was called")
			}
		})
	}

	// Whatever goes wrong on the app's side is app.ui_failed.
	for _, tc := range []struct {
		name   string
		status int
		body   string
		err    error
	}{
		{"unreachable", 0, "", errors.New("dial: connection refused")},
		{"not 200", http.StatusInternalServerError, `{"type":"text","text":"x"}`, nil},
		{"not a tree", http.StatusOK, `{"type":"script"}`, nil},
		{"too large", http.StatusOK, `{"type":"text","text":"` + strings.Repeat("x", 256<<10) + `"}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls.status, calls.body, calls.err = tc.status, tc.body, tc.err
			assertProblem(t, env.renderUI(t, "s1", board.AppID, `{"slot":"settings_page"}`), http.StatusBadGateway, "app.ui_failed")
		})
	}

	// Without the server's secret key nothing is signed or sent.
	calls.status, calls.body, calls.err = http.StatusOK, `{"type":"divider"}`, nil
	key := env.api.opts.SecretKey
	env.api.opts.SecretKey = nil
	before := len(calls.calls)
	assertProblem(t, env.renderUI(t, "s1", board.AppID, `{"slot":"settings_page"}`), http.StatusUnprocessableEntity, "app.secret_key_missing")
	if len(calls.calls) != before {
		t.Fatal("sent without a secret")
	}
	env.api.opts.SecretKey = key

	// An uninstalled app renders nothing.
	if rec := env.session(t, "admin", http.MethodDelete, "/v1/apps/"+board.AppID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("uninstall = %d %s", rec.Code, rec.Body)
	}
	assertProblem(t, env.renderUI(t, "s1", board.AppID, `{"slot":"settings_page"}`), http.StatusNotFound, "app.not_found")
}
