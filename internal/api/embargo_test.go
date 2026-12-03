package api

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestEmbargo_HidesTheItemEverywhereUntilItEnds proves that an embargoed
// item (not confidential) doesn't leak through any read endpoint or the
// event feed to a viewer without explicit access, even one holding
// confidential:read, and that it shows up once the embargo has passed.
func TestEmbargo_HidesTheItemEverywhereUntilItEnds(t *testing.T) {
	env := newProposalsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:read", "items:write", "items:read", "comments:write", "comments:read", "confidential:read")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "Zebra launch plan"}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": syncComment1, "item_id": item2, "body_md": "zebra comment"}))
	until := env.clock.Now().Add(10 * time.Minute)
	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item2, "confidential": false, "embargo_until": until.Format(time.RFC3339)}))

	reviewer := env.issue(t, reviewerID, "", "projects:read", "items:read", "comments:read", "confidential:read")
	notFound := []string{
		"/v1/items/" + item2,
		"/v1/item-refs/WEB-2",
		"/v1/items/" + item2 + "/comments",
		"/v1/items/" + item2 + "/events",
	}
	lists := []string{
		"/v1/projects/" + newProject + "/items",
		"/v1/search/items?q=zebra",
		"/v1/search/items",
		"/v1/sync/snapshot?scope=" + newProject,
	}
	mentions := func(body string) bool {
		return strings.Contains(body, item2) || strings.Contains(body, syncComment1) || strings.Contains(strings.ToLower(body), "zebra")
	}

	for _, path := range notFound {
		if rec := env.get(path, "Bearer "+reviewer); rec.Code != http.StatusNotFound || mentions(rec.Body.String()) {
			t.Errorf("during the embargo, GET %s = %d %s", path, rec.Code, rec.Body)
		}
	}
	for _, path := range lists {
		if rec := env.get(path, "Bearer "+reviewer); rec.Code != http.StatusOK || mentions(rec.Body.String()) {
			t.Errorf("during the embargo, GET %s = %d %s", path, rec.Code, rec.Body)
		}
	}
	seen, _ := env.feed(t, reviewer, 1000)
	for _, ev := range seen {
		if strings.HasSuffix(ev, item2) || strings.HasSuffix(ev, syncComment1) {
			t.Errorf("during the embargo, the feed sent %s", ev)
		}
	}
	// The creator still sees it.
	if rec := env.get("/v1/items/"+item2, "Bearer "+env.token); rec.Code != http.StatusOK {
		t.Fatalf("creator: GET item = %d", rec.Code)
	}

	// At the end of the embargo the item is restricted no longer.
	env.clock.Advance(10 * time.Minute) // access tokens outlive this
	for _, path := range notFound {
		if rec := env.get(path, "Bearer "+reviewer); rec.Code != http.StatusOK {
			t.Errorf("after the embargo, GET %s = %d %s", path, rec.Code, rec.Body)
		}
	}
	for _, path := range lists {
		if rec := env.get(path, "Bearer "+reviewer); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), item2) {
			t.Errorf("after the embargo, GET %s = %d without the item", path, rec.Code)
		}
	}
}
