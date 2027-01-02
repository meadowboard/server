package api

import (
	"fmt"
	"slices"
	"testing"
)

func TestRequests_LinkItems(t *testing.T) {
	env := newItemsEnv(t)
	env.withRequest(t)
	team := env.issue(t, testHumanID, "", "requests:read", "requests:write", "items:read", "confidential:read")
	app := env.issue(t, filesAppActor, "", "requests:read", "requests:write", "items:read")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "Export fails"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "Embargoed fix"}))
	link := func(item string) map[string]any { return map[string]any{"request_id": request1, "item_id": item} }

	decodeResult(t, env.sendAs(t, team, "linkRequestItem", link(item1)))
	ev := env.lastEvent(t, "request.item_linked")
	if ev.Subject.Kind != "request" || ev.Subject.ID != request1 {
		t.Fatalf("request.item_linked = %+v", ev)
	}
	seq := env.headSeq(t)
	decodeResult(t, env.sendAs(t, team, "linkRequestItem", link(item1)))
	if env.headSeq(t) != seq {
		t.Fatal("linking again wrote an event")
	}
	decodeResult(t, env.sendAs(t, team, "linkRequestItem", link(item2)))
	want := slices.Sorted(slices.Values([]string{item1, item2}))
	if detail, _ := env.request(t, team, request1); !slices.Equal(detail.Request.ItemIDs, want) {
		t.Fatalf("item_ids = %v", detail.Request.ItemIDs)
	}
	if got := env.requests(t, team, "?item_id="+item1); len(got) != 1 || got[0].ID != request1 {
		t.Fatalf("by item = %+v", got)
	}
	if got := env.requests(t, team, "?item_id="+item3); len(got) != 0 {
		t.Fatalf("by an unlinked item = %+v", got)
	}

	// A reader sees only the linked items it may see.
	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item2, "confidential": true, "embargo_until": nil}))
	if detail, _ := env.request(t, app, request1); !slices.Equal(detail.Request.ItemIDs, []string{item1}) {
		t.Fatalf("the app sees item_ids %v", detail.Request.ItemIDs)
	}
	if got := env.requests(t, app, ""); len(got) != 1 || !slices.Equal(got[0].ItemIDs, []string{item1}) {
		t.Fatalf("the app's list = %+v", got)
	}
	// And can't link or unlink one it can't see, nor link without items:read.
	assertProblem(t, env.sendAs(t, app, "unlinkRequestItem", link(item2)), 404, "item.not_found")
	noItems := env.issue(t, testHumanID, "", "requests:read", "requests:write")
	assertProblem(t, env.sendAs(t, noItems, "linkRequestItem", link(item1)), 404, "item.not_found")

	decodeResult(t, env.sendAs(t, team, "unlinkRequestItem", link(item2)))
	env.lastEvent(t, "request.item_unlinked")
	seq = env.headSeq(t)
	decodeResult(t, env.sendAs(t, team, "unlinkRequestItem", link(item2)))
	if env.headSeq(t) != seq {
		t.Fatal("unlinking again wrote an event")
	}

	// Deleting the item removes its links.
	decodeResult(t, env.send(t, "deleteItem", map[string]any{"item_id": item1}))
	if detail, _ := env.request(t, team, request1); len(detail.Request.ItemIDs) != 0 {
		t.Fatalf("after deleting the item = %v", detail.Request.ItemIDs)
	}

	// A request links to at most 20 items.
	for i := range 21 {
		id := fmt.Sprintf("0193a5e0-0000-7000-8000-%012d", 920000+i)
		decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": id, "project_id": newProject, "title": "x"}))
		if i < 20 {
			decodeResult(t, env.sendAs(t, team, "linkRequestItem", link(id)))
			continue
		}
		assertProblem(t, env.sendAs(t, team, "linkRequestItem", link(id)), 422, "request.item_limit_reached")
	}
}
