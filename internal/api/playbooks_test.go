package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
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

// The agency and support desk playbooks render to steps that a change set
// applies.
func TestPlaybooks_AgencyAndSupportDesk(t *testing.T) {
	tests := []struct {
		id                              string
		answers                         map[string]any
		key                             string
		statuses, labels, fields, views int
		extraStatus                     string
		fieldKeys                       []string
	}{
		{
			id:      "core.agency",
			answers: map[string]any{"client_name": "Acme", "project_key": "ACME", "services": []string{"Design", "Development"}},
			key:     "ACME", statuses: 6, labels: 2, fields: 2, views: 2,
			extraStatus: "msg:playbook.agency.status_client_review",
			fieldKeys:   []string{"billable", "budget"},
		},
		{
			id:      "core.agency",
			answers: map[string]any{"client_name": "Globex", "project_key": "GLX", "track_billable": false, "track_budget": false},
			key:     "GLX", statuses: 6, labels: 0, fields: 0, views: 2,
			extraStatus: "msg:playbook.agency.status_client_review",
		},
		{
			id:      "core.support_desk",
			answers: map[string]any{"project_name": "Help", "project_key": "HELP", "channels": []string{"Email", "Chat", "Phone"}, "reopen_on_reply": false},
			key:     "HELP", statuses: 7, labels: 3, fields: 1, views: 3,
			extraStatus: "msg:playbook.support_desk.status_waiting_on_customer",
			fieldKeys:   []string{"customer"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			env := newItemsEnv(t)
			env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "admin"}
			rec := env.renderPlaybook(t, tt.id, tt.answers)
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
			var p *configProjectJSON
			for i := range cfg.Projects {
				if cfg.Projects[i].Project.Key == tt.key {
					p = &cfg.Projects[i]
				}
			}
			if p == nil || len(p.Statuses) != tt.statuses || len(p.Labels) != tt.labels {
				t.Fatalf("project = %+v", p)
			}
			if !slices.ContainsFunc(p.Statuses, func(s wire.Status) bool { return s.Name != nil && *s.Name == tt.extraStatus }) {
				t.Fatalf("statuses = %+v", p.Statuses)
			}
			var keys []string
			for _, f := range cfg.Fields {
				if f.ProjectID == nil || *f.ProjectID != p.Project.ID {
					t.Fatalf("field %q is not the project's", f.Key)
				}
				keys = append(keys, f.Key)
			}
			if len(cfg.Fields) != tt.fields || !slices.Equal(keys, tt.fieldKeys) {
				t.Fatalf("fields = %v", keys)
			}
			if len(cfg.Views) != tt.views {
				t.Fatalf("views = %+v", cfg.Views)
			}
			if len(cfg.Automations) != 0 {
				t.Fatalf("automations = %+v", cfg.Automations)
			}
		})
	}
}

// The support desk playbook's automation, applied by an admin, moves a
// request waiting on the customer back to "Waiting on us" when anyone
// but its assignee comments.
func TestPlaybooks_SupportDeskReopensOnReply(t *testing.T) {
	env := newRunnerEnv(t)
	rec := env.renderPlaybook(t, "core.support_desk", map[string]any{"project_name": "Help", "project_key": "HELP"})
	var rendered struct {
		Title string
		Steps []any
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rendered); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("render = %d %s", rec.Code, rec.Body)
	}
	decodeResult(t, env.send(t, "createChangeSet", map[string]any{"change_set_id": changeSetA, "title": rendered.Title, "steps": rendered.Steps}))
	if p := env.previewAsSession(t, testHumanID, "admin", changeSetA); !p.OK {
		t.Fatalf("preview = %+v", p)
	}
	wantApplied(t, env.asSession(t, testHumanID, "admin", "applyChangeSet", map[string]any{"change_set_id": changeSetA, "expected_config_version": env.config(t, env.token).ConfigVersion}))

	cfg := env.config(t, env.token)
	if len(cfg.Automations) != 1 || cfg.Automations[0].Name != "msg:playbook.support_desk.automation_reopen" || cfg.Automations[0].RunAsActorID != testHumanID {
		t.Fatalf("automations = %+v", cfg.Automations)
	}
	var help *configProjectJSON
	for i := range cfg.Projects {
		if cfg.Projects[i].Project.Key == "HELP" {
			help = &cfg.Projects[i]
		}
	}
	status := map[string]string{}
	for _, s := range help.Statuses {
		if s.Name != nil {
			status[*s.Name] = s.ID
		}
	}
	waitingOnUs, waitingOnCustomer := status["msg:playbook.support_desk.status_waiting_on_us"], status["msg:playbook.support_desk.status_waiting_on_customer"]

	const request = "0193a5e0-0000-7000-8000-00000000a7f1"
	wantApplied(t, env.asSession(t, testHumanID, "admin", "createItem", map[string]any{"item_id": request, "project_id": help.Project.ID, "title": "Login broken",
		"status_id": waitingOnCustomer, "assignee_actor_id": testHumanID}))
	statusOf := func() string { return env.item(t, request).Item.StatusID }

	// The assignee's own follow-up keeps it waiting on the customer.
	wantApplied(t, env.asSession(t, testHumanID, "admin", "addComment", map[string]any{"comment_id": "0193a5e0-0000-7000-8000-00000000a7f2", "item_id": request, "body_md": "Any update?"}))
	env.run(t)
	if got := statusOf(); got != waitingOnCustomer {
		t.Fatalf("after the assignee's comment: status %s, want waiting on customer", got)
	}
	// Someone else's reply reopens it.
	wantApplied(t, env.asSession(t, reviewerID, "member", "addComment", map[string]any{"comment_id": "0193a5e0-0000-7000-8000-00000000a7f3", "item_id": request, "body_md": "Here it is"}))
	env.run(t)
	if got := statusOf(); got != waitingOnUs {
		t.Fatalf("after a reply: status %s, want waiting on us", got)
	}
}
