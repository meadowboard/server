package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestAPI_ReadsCheckTheirScopes checks every read operation against its
// x-meadowboard-scopes extension: a token without any of the listed scopes
// gets 403 permission.scope_missing, and a token with one of them gets past
// the scope check. Reads are GETs, or POSTs whose query is a JSON body
// (such as POST /search/similar); a POST is sent an empty JSON object.
func TestAPI_ReadsCheckTheirScopes(t *testing.T) {
	c, err := loadContract()
	if err != nil {
		t.Fatal(err)
	}
	env := newTestEnv(t)
	param := regexp.MustCompile(`\{[^}]+\}`)
	const id = "0193a5e0-0000-7000-8000-000000000001"
	for _, rt := range c.routes {
		op := rt.method + " " + rt.template
		raw, ok := rt.op["x-meadowboard-scopes"].([]any)
		if !ok || slices.Contains(pendingOperations, op) {
			continue
		}
		if rt.method != http.MethodGet && rt.method != http.MethodPost {
			t.Errorf("%s: x-meadowboard-scopes is for read operations", op)
			continue
		}
		read := func(path, authorization string) *httptest.ResponseRecorder {
			if rt.method == http.MethodGet {
				return env.get(path, authorization)
			}
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", authorization)
			rec := httptest.NewRecorder()
			env.api.ServeHTTP(rec, req)
			return rec
		}
		var scopes []string
		for _, s := range raw {
			scopes = append(scopes, s.(string))
		}
		path := "/v1" + param.ReplaceAllString(rt.template, id) + "?scope=" + id
		t.Run(rt.op["operationId"].(string), func(t *testing.T) {
			without := read(path, "Bearer "+env.issue(t, testAgentID, testHumanID, "items:propose"))
			var p struct {
				ReasonKey string `json:"reason_key"`
			}
			_ = json.Unmarshal(without.Body.Bytes(), &p)
			if without.Code != http.StatusForbidden || p.ReasonKey != "permission.scope_missing" {
				t.Errorf("without %v: got %d %s, want 403 permission.scope_missing", scopes, without.Code, without.Body)
			}
			for _, s := range scopes {
				if with := read(path, "Bearer "+env.issue(t, testAgentID, testHumanID, s)); with.Code == http.StatusForbidden {
					t.Errorf("with %s: got 403 %s", s, with.Body)
				}
			}
		})
	}
}
