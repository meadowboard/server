package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

func (e *itemsEnv) query(t *testing.T, token, params string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/items/query"+params, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	return rec
}

func queryTitles(t *testing.T, rec *httptest.ResponseRecorder) ([]string, *string) {
	t.Helper()
	var out itemListJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("query = %d %s", rec.Code, rec.Body)
	}
	titles := []string{}
	for _, it := range out.Items {
		titles = append(titles, it.Title)
	}
	return titles, out.NextCursor
}

func TestQueryItems(t *testing.T) {
	env := newItemsEnv(t)
	for i, it := range []map[string]any{
		{"title": "urgent", "priority": 1, "due_on": "2026-12-01"},
		{"title": "high", "priority": 2, "due_on": "2026-12-03"},
		{"title": "secret", "priority": 1, "confidential": true},
		{"title": "none", "priority": 0},
	} {
		it["item_id"] = "0193a5e0-0000-7000-8000-0000000d000" + string(rune('1'+i))
		it["project_id"] = newProject
		decodeResult(t, env.send(t, "createItem", it))
	}
	urgent := map[string]any{"filter": map[string]any{"field": "priority", "op": "in", "value": []int{1, 2}}, "order_by": map[string]any{"field": "due_on", "direction": "desc"}}

	titles, _ := queryTitles(t, env.query(t, env.token, "", urgent))
	if !slices.Equal(titles, []string{"high", "urgent", "secret"}) {
		t.Fatalf("titles = %v", titles)
	}
	// Without confidential:read, the confidential item is left out.
	reader := env.issue(t, testHumanID, "", "items:read")
	titles, _ = queryTitles(t, env.query(t, reader, "", urgent))
	if !slices.Equal(titles, []string{"high", "urgent"}) {
		t.Fatalf("titles without confidential:read = %v", titles)
	}
	// No filter matches everything, in rank order.
	if titles, _ := queryTitles(t, env.query(t, env.token, "", map[string]any{})); len(titles) != 4 {
		t.Fatalf("all = %v", titles)
	}

	// Paging, and a cursor is tied to its body.
	titles, next := queryTitles(t, env.query(t, env.token, "?limit=2", urgent))
	if len(titles) != 2 || next == nil {
		t.Fatalf("first page = %v %v", titles, next)
	}
	rest, last := queryTitles(t, env.query(t, env.token, "?limit=2&cursor="+*next, urgent))
	if !slices.Equal(rest, []string{"secret"}) || last != nil {
		t.Fatalf("second page = %v %v", rest, last)
	}
	other := map[string]any{"filter": urgent["filter"]}
	assertProblem(t, env.query(t, env.token, "?limit=2&cursor="+*next, other), 400, "problem.cursor_invalid")

	// Relative dates use the caller's today.
	due := map[string]any{"filter": map[string]any{"field": "due_on", "op": "before", "value": "@today"}, "today": "2026-12-02"}
	if titles, _ := queryTitles(t, env.query(t, env.token, "", due)); !slices.Equal(titles, []string{"urgent"}) {
		t.Fatalf("due before today = %v", titles)
	}

	rec := env.query(t, env.token, "", map[string]any{"filter": map[string]any{"all": []any{map[string]any{"field": "priority", "op": "in", "value": []int{9}}}}})
	assertProblem(t, rec, 400, "filter.invalid")
	var p Problem
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	if p.Detail != "/all/0" {
		t.Fatalf("detail = %q", p.Detail)
	}
	assertProblem(t, env.query(t, env.token, "", map[string]any{"order_by": map[string]any{"field": "title"}}), 400, "problem.bad_request")
	assertProblem(t, env.query(t, env.token, "", map[string]any{"today": "tomorrow"}), 400, "problem.bad_request")
	projects := env.issue(t, testHumanID, "", "projects:read")
	assertProblem(t, env.query(t, projects, "", map[string]any{}), 403, "permission.scope_missing")
}

func TestQueryItems_OrderByCustomField(t *testing.T) {
	env := newItemsEnv(t)
	ctx := context.Background()
	values := []struct{ title, value string }{
		{"zeta", `"Zeta"`}, {"acme", `"acme"`}, {"ten", `10`}, {"two", `2`}, {"yes", `true`}, {"unset", ``}, {"huge", `1.7976931348623157e308`}, {"tiny", `-5e-324`},
	}
	for i, v := range values {
		id := "0193a5e0-0000-7000-8000-0000000d001" + string(rune('1'+i))
		decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": id, "project_id": newProject, "title": v.title}))
		if v.value == "" {
			continue
		}
		if err := env.db.InTx(ctx, func(tx *store.Tx) error {
			return tx.SetCustomFieldValue(ctx, id, "workspace", "code", json.RawMessage(v.value), env.clock.Now())
		}); err != nil {
			t.Fatal(err)
		}
	}
	asc := map[string]any{"order_by": map[string]any{"field": "field:code"}}
	desc := map[string]any{"order_by": map[string]any{"field": "field:code", "direction": "desc"}}
	for _, tt := range []struct {
		body map[string]any
		want []string
	}{
		{asc, []string{"tiny", "two", "ten", "huge", "acme", "zeta", "yes", "unset"}},
		{desc, []string{"yes", "zeta", "acme", "huge", "ten", "two", "tiny", "unset"}},
	} {
		// One item a page, so every position goes through a cursor.
		var got []string
		cursor := ""
		for range 10 {
			titles, next := queryTitles(t, env.query(t, env.token, "?limit=1"+cursor, tt.body))
			got = append(got, titles...)
			if next == nil {
				break
			}
			cursor = "&cursor=" + *next
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("order %v = %v, want %v", tt.body["order_by"], got, tt.want)
		}
	}
	assertProblem(t, env.query(t, env.token, "", map[string]any{"order_by": map[string]any{"field": "field:Code"}}), 400, "problem.bad_request")

	// Views take the same orders.
	decodeResult(t, env.send(t, "createView", map[string]any{"view_id": viewMine, "name": "By code", "scope": map[string]any{"kind": "project", "id": newProject}, "order_by": map[string]any{"field": "field:code", "direction": "desc"}}))
	assertProblem(t, env.send(t, "createView", map[string]any{"view_id": viewTeam, "name": "Bad", "scope": map[string]any{"kind": "project", "id": newProject}, "order_by": map[string]any{"field": "field:"}}), 400, "mutation.args_invalid")
}
