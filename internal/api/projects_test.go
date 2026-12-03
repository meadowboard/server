package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/store"
)

const (
	testProjectWS      = "0193a5e0-0000-7000-8000-00000000d001"
	testProjectPrivate = "0193a5e0-0000-7000-8000-00000000d002"
	testProjectOld     = "0193a5e0-0000-7000-8000-00000000d003"
)

// withProjects adds a workspace project with a workflow, a private project
// the test human is not a member of, and an archived project.
func (e *testEnv) withProjects(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	now := e.clock.Now()
	todo := "status.todo"
	custom := "Waiting for review"
	err := e.db.InTx(ctx, func(tx *store.Tx) error {
		for _, p := range []store.Project{
			{ID: testProjectWS, Key: "WEB", Name: "Website", Visibility: "workspace", CreatedAt: now},
			{ID: testProjectPrivate, Key: "SEC", Name: "Security", Visibility: "private", CreatedAt: now},
			{ID: testProjectOld, Key: "OLD", Name: "Old", Visibility: "workspace", CreatedAt: now},
		} {
			if err := tx.InsertProject(ctx, p); err != nil {
				return err
			}
		}
		for _, s := range []store.Status{
			{ID: "0193a5e0-0000-7000-8000-00000000d102", ProjectID: testProjectWS, Name: &custom, Category: "in_progress", Position: 2},
			{ID: "0193a5e0-0000-7000-8000-00000000d101", ProjectID: testProjectWS, NameKey: &todo, Category: "todo", Position: 1},
		} {
			if err := tx.InsertStatus(ctx, s, now); err != nil {
				return err
			}
		}
		if err := tx.InsertLabel(ctx, store.Label{ID: "0193a5e0-0000-7000-8000-00000000d201", ProjectID: testProjectWS, Name: "Bug", ColorToken: "red"}, now); err != nil {
			return err
		}
		if err := tx.InsertCycle(ctx, store.Cycle{ID: "0193a5e0-0000-7000-8000-00000000d301", ProjectID: testProjectWS, Name: "Week 1",
			StartsOn: time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC), EndsOn: time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)}, now); err != nil {
			return err
		}
		_, err := tx.SetProjectArchived(ctx, testProjectOld, &now, now)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestListProjects_ShowsVisibleProjectsAndPages(t *testing.T) {
	env := newTestEnv(t)
	env.withProjects(t)
	token := env.issue(t, testAgentID, testHumanID, "projects:read")

	rec := env.get("/v1/projects", "Bearer "+token)
	var page projectListJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	if len(page.Projects) != 1 || page.Projects[0].Key != "WEB" || page.NextCursor != nil {
		t.Fatalf("without archived = %s", rec.Body)
	}

	var keys []string
	cursor := ""
	for range 3 {
		rec = env.get("/v1/projects?archived=true&limit=1"+cursor, "Bearer "+token)
		page = projectListJSON{}
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || len(page.Projects) != 1 {
			t.Fatalf("page = %s", rec.Body)
		}
		keys = append(keys, page.Projects[0].Key)
		if page.NextCursor == nil {
			break
		}
		cursor = "&cursor=" + *page.NextCursor
	}
	if len(keys) != 2 || keys[0] != "OLD" || keys[1] != "WEB" {
		t.Fatalf("pages = %v, want [OLD WEB] (the private project is hidden)", keys)
	}
}

func TestGetProject_ReturnsTheWorkflow(t *testing.T) {
	env := newTestEnv(t)
	env.withProjects(t)
	token := env.issue(t, testAgentID, testHumanID, "projects:read")

	rec := env.get("/v1/projects/"+testProjectWS, "Bearer "+token)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	var got map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	statuses := got["statuses"].([]any)
	first, second := statuses[0].(map[string]any), statuses[1].(map[string]any)
	if first["name_key"] != "status.todo" || first["name"] != nil || second["name"] != "Waiting for review" || second["name_key"] != nil {
		t.Fatalf("statuses = %v", statuses)
	}
	label := got["labels"].([]any)[0].(map[string]any)
	cycle := got["cycles"].([]any)[0].(map[string]any)
	if label["color"] != "red" || cycle["starts_on"] != "2027-01-04" || cycle["ends_on"] != "2027-01-10" {
		t.Fatalf("label = %v, cycle = %v", label, cycle)
	}
	if got["project"].(map[string]any)["archived_at"] != nil {
		t.Fatalf("project = %v", got["project"])
	}
}

func TestGetProject_NotFoundAndForbidden(t *testing.T) {
	env := newTestEnv(t)
	env.withProjects(t)
	withScope := env.issue(t, testAgentID, testHumanID, "projects:read")
	withoutScope := env.issue(t, testAgentID, testHumanID, "items:read")

	tests := []struct {
		name, path, token string
		status            int
		reason            string
	}{
		{"private project of someone else", "/v1/projects/" + testProjectPrivate, withScope, 404, "project.not_found"},
		{"unknown project", "/v1/projects/0193a5e0-0000-7000-8000-00000000d999", withScope, 404, "project.not_found"},
		{"not a uuid", "/v1/projects/WEB", withScope, 404, "project.not_found"},
		{"scope missing on get", "/v1/projects/" + testProjectWS, withoutScope, 403, "permission.scope_missing"},
		{"scope missing on list", "/v1/projects", withoutScope, 403, "permission.scope_missing"},
		{"bad cursor", "/v1/projects?cursor=***", withScope, 400, "problem.cursor_invalid"},
		{"limit too high", "/v1/projects?limit=201", withScope, 400, "problem.bad_request"},
		{"bad archived flag", "/v1/projects?archived=yes", withScope, 400, "problem.bad_request"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.get(tt.path, "Bearer "+tt.token), tt.status, tt.reason)
		})
	}
}

func TestAuthenticate_RejectsTokensWhosePrincipalLeftTheWorkspace(t *testing.T) {
	env := newTestEnv(t)
	token := env.issue(t, testAgentID, testHumanID, "projects:read")
	delete(env.api.opts.Directory.(fakeDirectory), "role:"+testHumanAccount)

	assertProblem(t, env.get("/v1/me", "Bearer "+token), http.StatusUnauthorized, "problem.unauthorized")
}

func TestAuthenticate_RejectsTokensWhosePrincipalIsDisabled(t *testing.T) {
	env := newTestEnv(t)
	token := env.issue(t, testAgentID, testHumanID, "projects:read")
	if err := env.db.InTx(context.Background(), func(tx *store.Tx) error {
		return tx.SetActorStatus(context.Background(), testHumanID, "disabled", env.clock.Now())
	}); err != nil {
		t.Fatal(err)
	}
	assertProblem(t, env.get("/v1/me", "Bearer "+token), http.StatusUnauthorized, "problem.unauthorized")
}
