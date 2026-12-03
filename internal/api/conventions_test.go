package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestConventions_AuthenticatedResponsesAreNotStored(t *testing.T) {
	env := newTestEnv(t)
	rec := env.get("/v1/me", "Bearer "+env.issue(t, testHumanID, ""))
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("GET /v1/me = %d, Cache-Control %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
}

func TestConventions_CursorsAreBoundToTheirFilters(t *testing.T) {
	env := newProposalsEnv(t)
	decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}, 1))
	decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["todo"]}, 1))

	var page proposalListResponse
	env.getJSON(t, "/v1/proposals?limit=1", env.token, &page)
	if page.NextCursor == nil {
		t.Fatalf("no cursor: %+v", page)
	}
	cursor := *page.NextCursor
	if code := env.getJSON(t, "/v1/proposals?limit=1&cursor="+cursor, env.token, &page); code != http.StatusOK {
		t.Fatalf("same filters = %d", code)
	}
	for _, q := range []string{"status=superseded&cursor=" + cursor, "cursor=not-a-cursor"} {
		assertProblem(t, env.get("/v1/proposals?"+q, "Bearer "+env.token), http.StatusBadRequest, "problem.cursor_invalid")
	}
}

func TestConventions_RateLimitsPerActor(t *testing.T) {
	env := newTestEnv(t)
	env.api.limits = newRateLimiter(env.clock, RateLimits{Requests: 3, Mutations: 1})
	human := env.issue(t, testHumanID, "", "projects:write", "projects:read")
	other := env.issue(t, testHumanID, "", "projects:read") // the same actor, another token

	for i := range 2 {
		rec := env.get("/v1/projects", "Bearer "+human)
		if rec.Code != http.StatusOK || rec.Header().Get("RateLimit-Policy") != `"requests";q=3;w=60` {
			t.Fatalf("request %d = %d, policy %q", i, rec.Code, rec.Header().Get("RateLimit-Policy"))
		}
	}
	if got := env.get("/v1/projects", "Bearer "+other).Header().Get("RateLimit"); got != `"requests";r=0;t=20` {
		t.Fatalf("RateLimit = %q", got)
	}
	rec := env.get("/v1/projects", "Bearer "+other)
	assertProblem(t, rec, http.StatusTooManyRequests, "problem.rate_limited")
	if rec.Header().Get("Retry-After") != "20" {
		t.Fatalf("Retry-After = %q", rec.Header().Get("Retry-After"))
	}
	// Another actor has its own bucket, and the bucket refills over time.
	if rec := env.get("/v1/me", "Bearer "+env.issue(t, testAgentID, testHumanID)); rec.Code != http.StatusOK {
		t.Fatalf("other actor = %d", rec.Code)
	}
	env.clock.Advance(20 * time.Second)
	if rec := env.get("/v1/projects", "Bearer "+human); rec.Code != http.StatusOK {
		t.Fatalf("after refill = %d", rec.Code)
	}

	// Mutations have their own, lower limit, and a limited mutation changes nothing.
	env.clock.Advance(time.Minute)
	decodeResult(t, env.mutate(t, human, createProjectBody(1, newProject, "WEB")))
	rec = env.mutate(t, human, createProjectBody(2, "0193a5e0-0000-7000-8000-00000000f003", "APP"))
	assertProblem(t, rec, http.StatusTooManyRequests, "problem.rate_limited")
	if rec.Header().Get("RateLimit-Policy") != `"mutations";q=1;w=60` {
		t.Fatalf("policy = %q", rec.Header().Get("RateLimit-Policy"))
	}
	if code := env.getJSON(t, "/v1/projects/0193a5e0-0000-7000-8000-00000000f003", human, &struct{}{}); code != http.StatusNotFound {
		t.Fatalf("limited mutation applied: %d", code)
	}

	// Requests without valid credentials are limited by address.
	env.clock.Advance(time.Minute)
	var last *httptest.ResponseRecorder
	for range 4 {
		last = env.get("/v1/me", "Bearer nope")
	}
	assertProblem(t, last, http.StatusTooManyRequests, "problem.rate_limited")
}

func TestConventions_ForgedCursorPositionsAreInvalid(t *testing.T) {
	env := newProposalsEnv(t)
	token := env.issue(t, testHumanID, "", "projects:read", "items:read", "comments:read", "members:read")
	forged := func(path string, position any) string {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		return path + "&cursor=" + *encodeCursor(r, position)
	}
	paths := []string{
		forged("/v1/search/items?q=one", searchCursor{ID: "not-a-uuid"}),
		forged("/v1/projects/"+newProject+"/items?status_category=todo", itemCursor{Rank: "a\x00", Number: 1}),
		forged("/v1/projects?archived=false", projectCursor{Key: "W\x00"}),
		forged("/v1/proposals?status=open", proposalCursor{ID: "x"}),
		forged("/v1/agents?status=active", agentCursor{ID: "x"}),
		forged("/v1/items/"+item1+"/comments?limit=5", commentCursor{ID: "x"}),
	}
	for _, path := range paths {
		t.Run(path[:strings.Index(path, "?")], func(t *testing.T) {
			assertProblem(t, env.get(path, "Bearer "+token), http.StatusBadRequest, "problem.cursor_invalid")
		})
	}
}
