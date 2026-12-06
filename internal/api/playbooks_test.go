package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

func (e *itemsEnv) renderPlaybook(t *testing.T, id string, answers map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"answers": answers})
	req := httptest.NewRequest(http.MethodPost, "/v1/playbooks/"+id+"/render", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e.token)
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	return rec
}

// The software team playbook renders to steps that a change set applies.
func TestPlaybooks_SoftwareTeam(t *testing.T) {
	env := newItemsEnv(t)
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}

	var list struct {
		Playbooks []struct {
			ID, Name  string
			Questions []struct{ ID, Label string }
		}
	}
	rec := env.get("/v1/playbooks", "Bearer "+env.token)
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	i := slices.IndexFunc(list.Playbooks, func(p struct {
		ID, Name  string
		Questions []struct{ ID, Label string }
	}) bool {
		return p.ID == "core.software_team"
	})
	if i < 0 || list.Playbooks[i].Name != "msg:playbook.software_team.name" || list.Playbooks[i].Questions[0].Label == "" {
		t.Fatalf("playbooks = %+v", list.Playbooks)
	}

	assertProblem(t, env.renderPlaybook(t, "core.nothing", map[string]any{}), http.StatusNotFound, "playbook.not_found")
	rec = env.renderPlaybook(t, "core.software_team", map[string]any{"project_name": "Mobile app", "project_key": "app"})
	assertProblem(t, rec, http.StatusBadRequest, "playbook.answers_invalid")
	if p := problemOf(t, rec); p.Detail != "/answers/project_key" {
		t.Fatalf("detail = %q", p.Detail)
	}

	rec = env.renderPlaybook(t, "core.software_team", map[string]any{"project_name": "Mobile app", "project_key": "APP", "areas": []string{"iOS", "Android"}})
	var rendered struct {
		Title string
		Steps []any
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rendered); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("render = %d %s", rec.Code, rec.Body)
	}
	decodeResult(t, env.send(t, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": rendered.Title, "steps": rendered.Steps}))
	if p, rec := env.preview(t, env.token, changeSetA); !p.OK {
		t.Fatalf("preview = %s", rec.Body)
	}
	decodeResult(t, env.send(t, "applyChangeSet", map[string]any{"change_set_id": changeSetA, "expected_config_version": env.config(t, env.token).ConfigVersion}))

	cfg := env.config(t, env.token)
	var app *configProjectJSON
	for i := range cfg.Projects {
		if cfg.Projects[i].Project.Key == "APP" {
			app = &cfg.Projects[i]
		}
	}
	if app == nil || app.Project.Name != "Mobile app" || len(app.Statuses) != 6 || len(app.Labels) != 4 || len(app.Releases) != 1 {
		t.Fatalf("project = %+v", app)
	}
	if s := app.Statuses[3]; s.Name == nil || *s.Name != "msg:playbook.software_team.status_review" || s.Category != "in_progress" {
		t.Fatalf("statuses = %+v", app.Statuses)
	}
	if len(cfg.Fields) != 1 || cfg.Fields[0].Key != "severity" || len(cfg.Fields[0].Options) != 4 {
		t.Fatalf("fields = %+v", cfg.Fields)
	}
	if len(cfg.Views) != 2 || cfg.Views[1].GroupBy == nil || *cfg.Views[1].GroupBy != "field:severity" {
		t.Fatalf("views = %+v", cfg.Views)
	}
}
