package api

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"
)

const otherProject = "0193a5e0-0000-7000-8000-00000000f0a2"

// search returns the titles of every result of a search, following
// cursors limit results at a time.
func (e *itemsEnv) search(t *testing.T, token string, params url.Values, limit int) []string {
	t.Helper()
	var titles []string
	params.Set("limit", strconv.Itoa(limit))
	for range 50 {
		var page itemListJSON
		if code := e.getJSON(t, "/v1/search/items?"+params.Encode(), token, &page); code != http.StatusOK {
			t.Fatalf("search %v: status = %d", params, code)
		}
		for _, it := range page.Items {
			titles = append(titles, it.Title)
		}
		if page.NextCursor == nil {
			return titles
		}
		params.Set("cursor", *page.NextCursor)
	}
	t.Fatal("search did not end")
	return nil
}

func TestSearchItems(t *testing.T) {
	env := newItemsEnv(t)
	create := func(id, project, title, body string, extra ...any) {
		t.Helper()
		args := map[string]any{"item_id": id, "project_id": project, "title": title, "body_md": body}
		for i := 0; i+1 < len(extra); i += 2 {
			args[extra[i].(string)] = extra[i+1]
		}
		decodeResult(t, env.send(t, "createItem", args))
		env.clock.Advance(time.Minute)
	}
	decodeResult(t, env.send(t, "createProject", map[string]any{"project_id": otherProject, "key": "OPS", "name": "Ops", "visibility": "workspace"}))
	create(item1, newProject, "Fix login on Safari", "")                               // WEB-1
	create(item2, newProject, "Crash report", "Seen by Žluťoučký kůň after the login") // WEB-2
	create(item3, newProject, "Secret login audit", "", "confidential", true)          // WEB-3
	create(item4, otherProject, "Login page redesign", "")                             // OPS-1
	create(item5, newProject, "Blog post", "catalogue of changes")                     // WEB-4
	decodeResult(t, env.send(t, "assign", map[string]any{"item_id": item2, "assignee_actor_id": testHumanID}))

	all := env.issue(t, testHumanID, "", "items:read", "confidential:read")
	open := env.issue(t, testHumanID, "", "items:read")
	tests := []struct {
		name   string
		token  string
		params url.Values
		want   []string
	}{
		{"title matches first, newest first", all, url.Values{"q": {"login"}}, []string{"Login page redesign", "Secret login audit", "Fix login on Safari", "Crash report"}},
		{"confidential items stay hidden", open, url.Values{"q": {"login"}}, []string{"Login page redesign", "Fix login on Safari", "Crash report"}},
		{"word prefix, any case", all, url.Values{"q": {"LOG"}}, []string{"Login page redesign", "Secret login audit", "Fix login on Safari", "Crash report"}},
		{"not inside a word", all, url.Values{"q": {"ogin"}}, nil},
		{"every word must match", all, url.Values{"q": {"login safari"}}, []string{"Fix login on Safari"}},
		{"accents are ignored both ways", all, url.Values{"q": {"zlutoucky KUN"}}, []string{"Crash report"}},
		{"accented query", all, url.Values{"q": {"café"}}, nil},
		{"reference first", all, url.Values{"q": {"web-4"}}, []string{"Blog post"}},
		{"one project", all, url.Values{"q": {"login"}, "project": {newProject}}, []string{"Secret login audit", "Fix login on Safari", "Crash report"}},
		{"punctuation only", all, url.Values{"q": {"!!"}}, nil},
		{"filter without text", all, url.Values{"assignee": {testHumanID}}, []string{"Crash report"}},
		{"everything without text", open, url.Values{}, []string{"Crash report", "Blog post", "Login page redesign", "Fix login on Safari"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, limit := range []int{1, 2, 9} {
				params := url.Values{}
				for k, v := range tt.params {
					params[k] = slices.Clone(v)
				}
				if got := env.search(t, tt.token, params, limit); !slices.Equal(got, tt.want) {
					t.Fatalf("limit %d: got %q, want %q", limit, got, tt.want)
				}
			}
		})
	}
}

func TestSearchItems_Errors(t *testing.T) {
	env := newItemsEnv(t)
	token := env.issue(t, testHumanID, "", "items:read")
	tests := []struct {
		query  string
		status int
		reason string
	}{
		{"q=", 400, "problem.bad_request"},
		{"q=" + url.QueryEscape(string(make([]byte, 201))), 400, "problem.bad_request"},
		{"status_category=someday", 400, "problem.bad_request"},
		{"assignee=me", 400, "problem.bad_request"},
		{"project=" + otherProject, 404, "project.not_found"},
		{"q=x&cursor=nope", 400, "problem.cursor_invalid"},
	}
	for _, tt := range tests {
		assertProblem(t, env.get("/v1/search/items?"+tt.query, "Bearer "+token), tt.status, tt.reason)
	}
	assertProblem(t, env.get("/v1/search/items?q=x", "Bearer "+env.issue(t, testHumanID, "", "projects:read")), 403, "permission.scope_missing")
}
