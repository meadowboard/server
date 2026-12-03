package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

const (
	testItem1 = "0193a5e0-0000-7000-8000-00000000e001" // plain, labelled Bug, assigned to the human, has an attachment
	testItem2 = "0193a5e0-0000-7000-8000-00000000e002" // plain
	testItem3 = "0193a5e0-0000-7000-8000-00000000e003" // confidential, created by the human
	testLabel = "0193a5e0-0000-7000-8000-00000000d201"
	testTodo  = "0193a5e0-0000-7000-8000-00000000d101"
)

func (e *testEnv) withItems(t *testing.T) {
	t.Helper()
	e.withProjects(t)
	ctx := context.Background()
	now := e.clock.Now()
	err := e.db.InTx(ctx, func(tx *store.Tx) error {
		for _, it := range []store.Item{
			{ID: testItem1, Title: "one", Rank: "a0", AssigneeActorID: testHumanID, LabelIDs: []string{testLabel}},
			{ID: testItem2, Title: "two", Rank: "a1"},
			{ID: testItem3, Title: "three", Rank: "a2", Confidential: true},
		} {
			n, err := tx.TakeItemNumber(ctx, testProjectWS)
			if err != nil {
				return err
			}
			it.ProjectID, it.Number, it.StatusID, it.CreatedBy, it.CreatedAt = testProjectWS, n, testTodo, testHumanID, now
			if err := tx.InsertItem(ctx, it); err != nil {
				return err
			}
		}
		if err := tx.InsertItemLink(ctx, store.ItemLink{FromItemID: testItem1, ToItemID: testItem3, Kind: "blocks"}, now); err != nil {
			return err
		}
		return tx.InsertAttachment(ctx, store.Attachment{ID: "0193a5e0-0000-7000-8000-00000000e101", ItemID: testItem1, URL: "https://example.com/a.png", Name: "a.png", CreatedBy: testHumanID, CreatedAt: now})
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (e *testEnv) listItemTitles(t *testing.T, path, token string) ([]string, *string) {
	t.Helper()
	rec := e.get(path, "Bearer "+token)
	var page itemListJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body)
	}
	var titles []string
	for _, it := range page.Items {
		titles = append(titles, it.Title)
	}
	return titles, page.NextCursor
}

func TestListItems_HidesConfidentialItemsWithoutTheScope(t *testing.T) {
	env := newTestEnv(t)
	env.withItems(t)
	plain := env.issue(t, testAgentID, testHumanID, "items:read")
	confidential := env.issue(t, testAgentID, testHumanID, "items:read", "confidential:read")

	path := "/v1/projects/" + testProjectWS + "/items"
	if got, _ := env.listItemTitles(t, path, plain); len(got) != 2 || got[0] != "one" || got[1] != "two" {
		t.Fatalf("without confidential:read = %v", got)
	}
	if got, _ := env.listItemTitles(t, path, confidential); len(got) != 3 || got[2] != "three" {
		t.Fatalf("with confidential:read = %v", got)
	}
}

func TestListItems_PagesAndFilters(t *testing.T) {
	env := newTestEnv(t)
	env.withItems(t)
	token := env.issue(t, testAgentID, testHumanID, "items:read")
	path := "/v1/projects/" + testProjectWS + "/items"

	first, cursor := env.listItemTitles(t, path+"?limit=1", token)
	if len(first) != 1 || first[0] != "one" || cursor == nil {
		t.Fatalf("first page = %v, cursor %v", first, cursor)
	}
	// The third item is confidential, so the second page is the last.
	if second, cursor := env.listItemTitles(t, path+"?limit=1&cursor="+*cursor, token); len(second) != 1 || second[0] != "two" || cursor != nil {
		t.Fatalf("second page = %v, cursor %v", second, cursor)
	}

	for _, q := range []string{"?label=" + testLabel, "?assignee=" + testHumanID, "?status_category=todo&label=" + testLabel} {
		if got, _ := env.listItemTitles(t, path+q, token); len(got) != 1 || got[0] != "one" {
			t.Fatalf("filter %s = %v", q, got)
		}
	}
	if got, _ := env.listItemTitles(t, path+"?status_category=done", token); len(got) != 0 {
		t.Fatalf("done items = %v", got)
	}
}

func TestGetItem_ReturnsVisibleLinksAndAttachments(t *testing.T) {
	env := newTestEnv(t)
	env.withItems(t)
	plain := env.issue(t, testAgentID, testHumanID, "items:read")
	confidential := env.issue(t, testAgentID, testHumanID, "items:read", "confidential:read")

	get := func(token string) itemDetailJSON {
		t.Helper()
		rec := env.get("/v1/items/"+testItem1, "Bearer "+token)
		var d itemDetailJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("status %d, body %s", rec.Code, rec.Body)
		}
		return d
	}
	d := get(plain)
	if d.Item.Number != 1 || d.Item.AssigneeActorID == nil || *d.Item.AssigneeActorID != testHumanID || len(d.Item.LabelIDs) != 1 || d.Item.CycleID != nil {
		t.Fatalf("item = %+v", d.Item)
	}
	if len(d.Links) != 0 || len(d.Attachments) != 1 || d.Attachments[0].Name != "a.png" {
		t.Fatalf("without confidential:read: links %v, attachments %v", d.Links, d.Attachments)
	}
	if d := get(confidential); len(d.Links) != 1 || d.Links[0].ToItemID != testItem3 {
		t.Fatalf("with confidential:read: links %v", d.Links)
	}

	var raw map[string]map[string]any
	_ = json.Unmarshal(env.get("/v1/items/"+testItem2, "Bearer "+plain).Body.Bytes(), &raw)
	for _, k := range []string{"assignee_actor_id", "cycle_id", "parent_item_id", "embargo_until"} {
		if v, ok := raw["item"][k]; !ok || v != nil {
			t.Fatalf("%s = %v (present %v), want null", k, v, ok)
		}
	}
}

func TestGetItemByRef(t *testing.T) {
	env := newTestEnv(t)
	env.withItems(t)
	plain := env.issue(t, testAgentID, testHumanID, "items:read")
	confidential := env.issue(t, testAgentID, testHumanID, "items:read", "confidential:read")
	noScope := env.issue(t, testAgentID, testHumanID, "projects:read")

	for _, ref := range []string{"WEB-1", "web-1", "Web-2"} {
		rec := env.get("/v1/items/by-ref/"+ref, "Bearer "+plain)
		var d itemDetailJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d, body %s", ref, rec.Code, rec.Body)
		}
		want := map[string]string{"WEB-1": testItem1, "web-1": testItem1, "Web-2": testItem2}[ref]
		if d.Item.ID != want || d.Links == nil || d.Attachments == nil {
			t.Fatalf("%s = %+v", ref, d)
		}
	}
	if rec := env.get("/v1/items/by-ref/WEB-3", "Bearer "+confidential); rec.Code != http.StatusOK {
		t.Fatalf("confidential item with confidential:read: status %d", rec.Code)
	}

	tests := []struct {
		name, ref, token string
		status           int
		reason           string
	}{
		{"confidential item", "WEB-3", plain, 404, "item.not_found"},
		{"unknown number", "WEB-99", plain, 404, "item.not_found"},
		{"unknown key", "NOPE-1", plain, 404, "item.not_found"},
		{"number zero", "WEB-0", plain, 404, "item.not_found"},
		{"key starting with a digit", "1WEB-1", plain, 404, "item.not_found"},
		{"no number", "WEB", plain, 404, "item.not_found"},
		{"number too long", "WEB-1234567890", plain, 404, "item.not_found"},
		{"scope missing", "WEB-1", noScope, 403, "permission.scope_missing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.get("/v1/items/by-ref/"+tt.ref, "Bearer "+tt.token), tt.status, tt.reason)
		})
	}
}

func TestItems_NotFoundForbiddenAndBadRequests(t *testing.T) {
	env := newTestEnv(t)
	env.withItems(t)
	token := env.issue(t, testAgentID, testHumanID, "items:read")
	noScope := env.issue(t, testAgentID, testHumanID, "projects:read")

	tests := []struct {
		name, path, token string
		status            int
		reason            string
	}{
		{"confidential item", "/v1/items/" + testItem3, token, 404, "item.not_found"},
		{"unknown item", "/v1/items/0193a5e0-0000-7000-8000-00000000e999", token, 404, "item.not_found"},
		{"item id not a uuid", "/v1/items/WEB-1", token, 404, "item.not_found"},
		{"items of a hidden project", "/v1/projects/" + testProjectPrivate + "/items", token, 404, "project.not_found"},
		{"scope missing on get", "/v1/items/" + testItem1, noScope, 403, "permission.scope_missing"},
		{"scope missing on list", "/v1/projects/" + testProjectWS + "/items", noScope, 403, "permission.scope_missing"},
		{"unknown status category", "/v1/projects/" + testProjectWS + "/items?status_category=open", token, 400, "problem.bad_request"},
		{"assignee not a uuid", "/v1/projects/" + testProjectWS + "/items?assignee=me", token, 400, "problem.bad_request"},
		{"cursor that is not base64", "/v1/projects/" + testProjectWS + "/items?cursor=!!!", token, 400, "problem.cursor_invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.get(tt.path, "Bearer "+tt.token), tt.status, tt.reason)
		})
	}
}
