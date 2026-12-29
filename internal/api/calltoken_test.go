package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/store"
)

const driveManifestURL = "https://drive.example.com/manifest.json"

// callTokenEnv has an installed app whose attach tool acts for its caller
// and whose list tool doesn't.
type callTokenEnv struct {
	*appsEnv
	appID string
	calls *fakeAppCalls
}

func newCallTokenEnv(t *testing.T, granted ...string) *callTokenEnv {
	t.Helper()
	env := newAppsEnv(t)
	m := manifestJSON("com.example.drive", "https://drive.example.com", `"mcp_tool_prefix":"drive","mcp_tools":[
		{"name":"attach","description_key":"tools.attach","endpoint":"/mcp/attach","input_schema":{"type":"object"},"act_for_caller":true},
		{"name":"list","description_key":"tools.list","endpoint":"/mcp/list","input_schema":{"type":"object"}}]`)
	env.manifests[driveManifestURL] = strings.Replace(m, `"comments:write"`, `"comments:write","attachments:write"`, 1)
	if len(granted) == 0 {
		granted = []string{"items:read", "attachments:write"}
	}
	app := env.install(t, driveManifestURL, granted...)
	calls := &fakeAppCalls{status: http.StatusOK, body: `{"content":[]}`}
	env.api.opts.AppCalls = calls
	return &callTokenEnv{appsEnv: env, appID: app.AppID, calls: calls}
}

// token calls a tool and returns the access token the app got.
func (e *callTokenEnv) token(t *testing.T, tool string, scopes ...string) string {
	t.Helper()
	if len(scopes) == 0 {
		scopes = []string{"items:read", "attachments:write"}
	}
	rec := e.appToolRequest(t, e.principal(t, testAgentID, scopes...), http.MethodPost, "/v1/app-tools/drive__"+tool, `{"arguments":{}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("call = %d %s", rec.Code, rec.Body)
	}
	var body struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(e.calls.calls[len(e.calls.calls)-1].Body, &body); err != nil {
		t.Fatal(err)
	}
	return body.AccessToken
}

func (e *callTokenEnv) attach(t *testing.T, token, itemID string) *httptest.ResponseRecorder {
	t.Helper()
	return e.as(t, token, "addAttachment", map[string]any{"attachment_id": mutationID(8000 + e.n), "item_id": itemID,
		"url": "https://drive.example.com/f/1", "name": "Plan.pdf"})
}

// seedOthersItems adds items of someone else: one in a private project that
// only the app was added to, and a confidential and an embargoed one in a
// project everyone sees.
func (e *callTokenEnv) seedOthersItems(t *testing.T) (private, confidential, embargoed string) {
	t.Helper()
	private, confidential, embargoed = "0193a5e0-0000-7000-8000-00000000d011", "0193a5e0-0000-7000-8000-00000000d012", "0193a5e0-0000-7000-8000-00000000d013"
	ctx, now := t.Context(), e.clock.Now()
	until := now.Add(24 * time.Hour)
	const project, status = "0193a5e0-0000-7000-8000-00000000d001", "0193a5e0-0000-7000-8000-00000000d002"
	if err := e.db.InTx(ctx, func(tx *store.Tx) error {
		if err := tx.InsertProject(ctx, store.Project{ID: project, Key: "SEC", Name: "Security", Visibility: "private", CreatedAt: now}); err != nil {
			return err
		}
		if err := tx.InsertStatus(ctx, store.Status{ID: status, ProjectID: project, Category: "todo", NameKey: new("status.todo"), Position: 1}, now); err != nil {
			return err
		}
		if err := tx.AddProjectMember(ctx, project, e.appID, reviewerID, now); err != nil {
			return err
		}
		for _, it := range []store.Item{
			{ID: private, ProjectID: project, StatusID: status},
			{ID: confidential, ProjectID: newProject, StatusID: e.statuses["todo"], Confidential: true},
			{ID: embargoed, ProjectID: newProject, StatusID: e.statuses["todo"], EmbargoUntil: &until},
		} {
			n, err := tx.TakeItemNumber(ctx, it.ProjectID)
			if err != nil {
				return err
			}
			it.Number, it.Title, it.Rank, it.CreatedBy, it.CreatedAt = n, "Secret plan", "b"+it.ID[34:], reviewerID, now
			if err := tx.InsertItem(ctx, it); err != nil {
				return err
			}
			// The app has access of its own, which must not count.
			if it.ProjectID == newProject {
				if _, err := tx.GrantItemAccess(ctx, it.ID, e.appID, reviewerID, now); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return private, confidential, embargoed
}

func TestCallToken_ActsForTheCallingAgent(t *testing.T) {
	env := newCallTokenEnv(t)
	if tok := env.token(t, "list"); tok != "" {
		t.Fatal("a tool without act_for_caller got a token")
	}

	// An agent whose changes need review gets a proposal, not a change.
	env.setAutonomy(t, "propose")
	res := decodeResult(t, env.attach(t, env.token(t, "attach"), item1))
	if res.Status != "proposed" {
		t.Fatalf("below the autonomy level = %+v", res)
	}
	if p := env.proposal(t, res.ProposalID); p.ProposerID != env.appID || p.OnBehalfOfID != testHumanID {
		t.Fatalf("proposal by %s for %s", p.ProposerID, p.OnBehalfOfID)
	}

	// One that may add attachments has the app add it, for the agent's principal.
	env.setAutonomy(t, "auto_low_risk")
	if res := decodeResult(t, env.attach(t, env.token(t, "attach"), item1)); res.Status != "applied" {
		t.Fatalf("at the autonomy level = %+v", res)
	}
	if ev := env.lastEvent(t, "attachment.added"); ev.ActorID != env.appID || ev.OnBehalfOfID != testHumanID {
		t.Fatalf("attachment.added by %s for %s", ev.ActorID, ev.OnBehalfOfID)
	}
}

func TestCallToken_SeesOnlyWhatTheCallerSees(t *testing.T) {
	// The app holds confidential:read, and so does the calling agent.
	env := newCallTokenEnv(t, "items:read", "attachments:write", "confidential:read")
	scopes := []string{"items:read", "attachments:write", "confidential:read"}
	env.setAutonomy(t, "auto")
	privateItem, confidentialItem, embargoedItem := env.seedOthersItems(t)

	own := env.issue(t, env.appID, "", "items:read", "confidential:read")
	for _, id := range []string{privateItem, confidentialItem, embargoedItem} {
		if rec := env.get("/v1/items/"+id, "Bearer "+own); rec.Code != http.StatusOK {
			t.Fatalf("the app itself = %d %s", rec.Code, rec.Body)
		}
	}
	tok := env.token(t, "attach", scopes...)
	if rec := env.get("/v1/items/"+item1, "Bearer "+tok); rec.Code != http.StatusOK {
		t.Fatalf("an item the caller sees = %d %s", rec.Code, rec.Body)
	}
	for name, id := range map[string]string{"private": privateItem, "confidential": confidentialItem, "embargoed": embargoedItem} {
		t.Run(name, func(t *testing.T) {
			assertProblem(t, env.get("/v1/items/"+id, "Bearer "+tok), http.StatusNotFound, "item.not_found")
			assertProblem(t, env.attach(t, tok, id), http.StatusNotFound, "item.not_found")
		})
	}
}

func TestCallToken_EndsWithTheCallAndWhatItReliesOn(t *testing.T) {
	env := newCallTokenEnv(t)
	env.setAutonomy(t, "auto")
	tok := env.token(t, "attach")
	path := "/v1/items/" + item1

	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/v1/sync/snapshot"}, {http.MethodGet, "/v1/sync/events"}, {http.MethodGet, "/v1/sync/stream"},
		{http.MethodPost, "/v1/exports"}, {http.MethodPost, "/v1/apps/" + env.appID + "/webhook/secret"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Header.Set("Authorization", "Bearer "+tok)
			rec := httptest.NewRecorder()
			env.api.ServeHTTP(rec, req)
			assertProblem(t, rec, http.StatusForbidden, "permission.denied")
		})
	}
	assertProblem(t, env.get(path, "Bearer "+tok+"x"), http.StatusUnauthorized, "problem.unauthorized")

	ctx := t.Context()
	pause := func(at *time.Time) {
		if err := env.db.InTx(ctx, func(tx *store.Tx) error { return tx.SetAgentPause(ctx, testAgentID, at) }); err != nil {
			t.Fatal(err)
		}
	}
	now := env.clock.Now()
	pause(&now)
	assertProblem(t, env.attach(t, tok, item1), http.StatusForbidden, "agent.paused")
	pause(nil)

	env.clock.Advance(appToolTimeout)
	assertProblem(t, env.get(path, "Bearer "+tok), http.StatusUnauthorized, "problem.unauthorized")

	tok = env.token(t, "attach")
	if rec := env.get(path, "Bearer "+tok); rec.Code != http.StatusOK {
		t.Fatalf("a new call = %d %s", rec.Code, rec.Body)
	}
	if rec := env.session(t, "admin", http.MethodDelete, "/v1/apps/"+env.appID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("uninstall = %d %s", rec.Code, rec.Body)
	}
	assertProblem(t, env.get(path, "Bearer "+tok), http.StatusUnauthorized, "problem.unauthorized")
}
