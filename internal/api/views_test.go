package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

const (
	viewMine   = "0193a5e0-0000-7000-8000-00000000c001"
	viewShared = "0193a5e0-0000-7000-8000-00000000c002"
	viewTeam   = "0193a5e0-0000-7000-8000-00000000c003"
)

func (e *itemsEnv) viewNames(t *testing.T, token, query string) []string {
	t.Helper()
	var out viewListJSON
	rec := e.get("/v1/views"+query, "Bearer "+token)
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("list views = %d %s", rec.Code, rec.Body)
	}
	names := []string{}
	for _, v := range out.Views {
		names = append(names, v.Name)
	}
	return names
}

// feedTypes returns the types of the events the token receives from the
// pull feed about subject.
func (e *itemsEnv) feedTypes(t *testing.T, token, subject string) []string {
	t.Helper()
	var out struct {
		Events []struct {
			Type    string
			Subject struct{ ID string } `json:"subject"`
		}
	}
	rec := e.get("/v1/sync/events?after=0&limit=1000", "Bearer "+token)
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("feed = %d %s", rec.Code, rec.Body)
	}
	types := []string{}
	for _, ev := range out.Events {
		if ev.Subject.ID == subject {
			types = append(types, ev.Type)
		}
	}
	return types
}

func TestViews_PersonalAndShared(t *testing.T) {
	env := newItemsEnv(t)
	env.colleague(t)
	grace := env.issue(t, reviewerID, "", "projects:read", "projects:write", "items:read")

	decodeResult(t, env.send(t, "createView", map[string]any{"view_id": viewMine, "name": "Mine", "scope": map[string]any{"kind": "project", "id": newProject}}))
	var created struct {
		View struct {
			Shared     bool
			Layout     string
			Filter     json.RawMessage
			OrderBy    struct{ Field, Direction string } `json:"order_by"`
			Properties []string
		}
	}
	_ = json.Unmarshal(env.lastEvent(t, "view.created").Payload, &created)
	if v := created.View; v.Shared || v.Layout != "list" || !jsonEqual(v.Filter, `{"all":[]}`) || v.OrderBy.Field != "rank" || v.OrderBy.Direction != "asc" || len(v.Properties) != 4 {
		t.Fatalf("defaults = %+v", v)
	}
	if names := env.viewNames(t, env.token, ""); !slices.Equal(names, []string{"Mine"}) {
		t.Fatalf("owner views = %v", names)
	}
	if names := env.viewNames(t, grace, ""); len(names) != 0 {
		t.Fatalf("someone else sees a personal view: %v", names)
	}
	if rec := env.get("/v1/views/"+viewMine, "Bearer "+grace); rec.Code != http.StatusNotFound {
		t.Fatalf("someone else gets a personal view: %d", rec.Code)
	}
	assertProblem(t, env.sendAs(t, grace, "updateView", map[string]any{"view_id": viewMine, "fields": map[string]any{"name": "Taken"}}), 404, "view.not_found")
	if types := env.feedTypes(t, grace, viewMine); len(types) != 0 {
		t.Fatalf("someone else receives %v", types)
	}
	if types := env.feedTypes(t, env.token, viewMine); !slices.Equal(types, []string{"view.created"}) {
		t.Fatalf("owner receives %v", types)
	}

	// A shared workspace view is seen and changed by members.
	filter := map[string]any{"all": []any{map[string]any{"field": "assignee", "op": "in", "value": []string{"@me"}}}}
	decodeResult(t, env.send(t, "createView", map[string]any{"view_id": viewShared, "name": "Board", "scope": map[string]any{"kind": "workspace"},
		"shared": true, "layout": "board", "filter": filter, "group_by": "status", "sub_group_by": "assignee", "order_by": map[string]any{"field": "priority"}, "properties": []string{"key", "labels"}}))
	if names := env.viewNames(t, grace, "?scope_kind=workspace"); !slices.Equal(names, []string{"Board"}) {
		t.Fatalf("shared views = %v", names)
	}
	decodeResult(t, env.sendAs(t, grace, "updateView", map[string]any{"view_id": viewShared, "fields": map[string]any{"name": "Our board", "sub_group_by": nil}}))
	var updated struct {
		Changes map[string]struct{ From, To any } `json:"changes"`
		Version int64
	}
	_ = json.Unmarshal(env.lastEvent(t, "view.updated").Payload, &updated)
	if len(updated.Changes) != 2 || updated.Changes["sub_group_by"].To != nil || updated.Version != 2 {
		t.Fatalf("view.updated = %+v", updated)
	}
	if types := env.feedTypes(t, grace, viewShared); !slices.Equal(types, []string{"view.created", "view.updated"}) {
		t.Fatalf("member receives %v", types)
	}
	// The calendar layout is stored and read back like the others.
	decodeResult(t, env.sendAs(t, grace, "updateView", map[string]any{"view_id": viewShared, "fields": map[string]any{"layout": "calendar"}}))
	if rec := env.get("/v1/views/"+viewShared, "Bearer "+env.token); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"layout":"calendar"`) {
		t.Fatalf("calendar view = %d %s", rec.Code, rec.Body)
	}
	// Making the personal view shared shows it to others.
	decodeResult(t, env.send(t, "updateView", map[string]any{"view_id": viewMine, "fields": map[string]any{"shared": true}}))
	if names := env.viewNames(t, grace, "?scope_kind=project&scope_id="+newProject); !slices.Equal(names, []string{"Mine"}) {
		t.Fatalf("project views = %v", names)
	}

	// Guests may not change shared views.
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "guest"}
	assertProblem(t, env.sendAs(t, grace, "deleteView", map[string]any{"view_id": viewShared}), 403, "permission.denied")
	assertProblem(t, env.sendAs(t, grace, "createView", map[string]any{"view_id": viewTeam, "name": "x", "scope": map[string]any{"kind": "workspace"}, "shared": true}), 403, "permission.denied")
	decodeResult(t, env.sendAs(t, grace, "createView", map[string]any{"view_id": viewTeam, "name": "Guest's own", "scope": map[string]any{"kind": "workspace"}}))

	decodeResult(t, env.send(t, "deleteView", map[string]any{"view_id": viewShared}))
	env.lastEvent(t, "view.deleted")
	if rec := env.get("/v1/views/"+viewShared, "Bearer "+env.token); rec.Code != http.StatusNotFound {
		t.Fatalf("deleted view = %d", rec.Code)
	}
}

func TestViews_Rejections(t *testing.T) {
	env := newItemsEnv(t)
	scope := map[string]any{"kind": "project", "id": newProject}
	rec := env.send(t, "createView", map[string]any{"view_id": viewMine, "name": "x", "scope": scope,
		"filter": map[string]any{"all": []any{map[string]any{"field": "priority", "op": "in", "value": []int{7}}}}})
	assertProblem(t, rec, 400, "filter.invalid")
	var res struct{ Detail string }
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res.Detail != "/filter/all/0" {
		t.Fatalf("detail = %q", res.Detail)
	}
	tests := []struct {
		name   string
		args   map[string]any
		status int
		reason string
	}{
		{"swimlanes without groups", map[string]any{"sub_group_by": "assignee"}, 400, "mutation.args_invalid"},
		{"same group twice", map[string]any{"group_by": "status", "sub_group_by": "status"}, 400, "mutation.args_invalid"},
		{"unknown layout", map[string]any{"layout": "gantt"}, 400, "mutation.args_invalid"},
		{"repeated property", map[string]any{"properties": []string{"key", "key"}}, 400, "mutation.args_invalid"},
		{"a custom field key with capitals", map[string]any{"group_by": "field:Severity"}, 400, "mutation.args_invalid"},
		{"a custom field property without a key", map[string]any{"properties": []string{"key", "field:"}}, 400, "mutation.args_invalid"},
		{"a custom field property twice", map[string]any{"properties": []string{"field:severity", "field:severity"}}, 400, "mutation.args_invalid"},
		{"unknown team", map[string]any{"scope": map[string]any{"kind": "team", "id": "0193a5e0-0000-7000-8000-00000000ffff"}}, 422, "team.not_found"},
		{"unknown project", map[string]any{"scope": map[string]any{"kind": "project", "id": "0193a5e0-0000-7000-8000-00000000ffff"}}, 422, "project.not_found"},
		{"workspace with an id", map[string]any{"scope": map[string]any{"kind": "workspace", "id": newProject}}, 400, "mutation.args_invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := map[string]any{"view_id": viewMine, "name": "x", "scope": scope}
			for k, v := range tt.args {
				args[k] = v
			}
			assertProblem(t, env.send(t, "createView", args), tt.status, tt.reason)
		})
	}
}

// Deleting a team deletes its views, with events.
func TestViews_DeletedWithTheirTeam(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createTeam", map[string]any{"team_id": teamWeb, "key": "WEB", "name": "Web"}))
	decodeResult(t, env.send(t, "createView", map[string]any{"view_id": viewTeam, "name": "Team board", "shared": true, "scope": map[string]any{"kind": "team", "id": teamWeb}}))
	decodeResult(t, env.send(t, "createView", map[string]any{"view_id": viewMine, "name": "My team view", "scope": map[string]any{"kind": "team", "id": teamWeb}}))
	if names := env.viewNames(t, env.token, "?scope_kind=team&scope_id="+teamWeb); len(names) != 2 {
		t.Fatalf("team views = %v", names)
	}
	decodeResult(t, env.send(t, "deleteTeam", map[string]any{"team_id": teamWeb}))
	if names := env.viewNames(t, env.token, ""); len(names) != 0 {
		t.Fatalf("views left = %v", names)
	}
	if types := env.feedTypes(t, env.token, viewTeam); !slices.Equal(types, []string{"view.created", "view.deleted"}) {
		t.Fatalf("team view events = %v", types)
	}
}

func jsonEqual(raw json.RawMessage, want string) bool {
	var a, b any
	return json.Unmarshal(raw, &a) == nil && json.Unmarshal([]byte(want), &b) == nil && reflect.DeepEqual(a, b)
}

// Views group by and show custom fields by key.
func TestViews_CustomFields(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createView", map[string]any{"view_id": viewMine, "name": "By severity", "scope": map[string]any{"kind": "project", "id": newProject},
		"layout": "board", "group_by": "field:severity", "sub_group_by": "assignee", "properties": []string{"key", "field:severity", "field:customer"}}))
	decodeResult(t, env.send(t, "updateView", map[string]any{"view_id": viewMine, "fields": map[string]any{"sub_group_by": "field:owner"}}))
	var got struct {
		GroupBy    string   `json:"group_by"`
		SubGroupBy string   `json:"sub_group_by"`
		Properties []string `json:"properties"`
	}
	rec := env.get("/v1/views/"+viewMine, "Bearer "+env.token)
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.GroupBy != "field:severity" || got.SubGroupBy != "field:owner" || len(got.Properties) != 3 {
		t.Fatalf("view = %d %s", rec.Code, rec.Body)
	}
}

func TestViews_Description(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createView", map[string]any{"view_id": viewMine, "name": "Release blockers", "scope": map[string]any{"kind": "project", "id": newProject},
		"description": "  Bugs to fix before the release. "}))
	description := func() string {
		t.Helper()
		var out viewListJSON
		if code := env.getJSON(t, "/v1/views", env.token, &out); code != http.StatusOK || len(out.Views) != 1 {
			t.Fatalf("views = %d %+v", code, out)
		}
		return out.Views[0].Description
	}
	if got := description(); got != "Bugs to fix before the release." {
		t.Fatalf("description = %q", got)
	}
	decodeResult(t, env.send(t, "updateView", map[string]any{"view_id": viewMine, "fields": map[string]any{"description": "Fix these first."}}))
	var p struct {
		Changes map[string]struct{ From, To string } `json:"changes"`
	}
	ev := env.lastEvent(t, "view.updated")
	_ = json.Unmarshal(ev.Payload, &p)
	if len(p.Changes) != 1 || p.Changes["description"].From != "Bugs to fix before the release." || p.Changes["description"].To != "Fix these first." {
		t.Fatalf("payload = %s", ev.Payload)
	}
	// Renaming keeps the description; empty clears it.
	decodeResult(t, env.send(t, "updateView", map[string]any{"view_id": viewMine, "fields": map[string]any{"name": "Blockers"}}))
	if got := description(); got != "Fix these first." {
		t.Fatalf("description after rename = %q", got)
	}
	decodeResult(t, env.send(t, "updateView", map[string]any{"view_id": viewMine, "fields": map[string]any{"description": ""}}))
	if got := description(); got != "" {
		t.Fatalf("cleared description = %q", got)
	}
	long := strings.Repeat("a", 501)
	assertProblem(t, env.send(t, "updateView", map[string]any{"view_id": viewMine, "fields": map[string]any{"description": long}}), 400, "mutation.args_invalid")
	assertProblem(t, env.send(t, "createView", map[string]any{"view_id": viewShared, "name": "X", "scope": map[string]any{"kind": "project", "id": newProject}, "description": long}), 400, "mutation.args_invalid")
}
