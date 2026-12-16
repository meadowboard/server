package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
)

func TestArchiveItem_HidesFromListsUntilRestored(t *testing.T) {
	env := newItemsEnv(t)
	const id = "0193a5e0-0000-7000-8000-0000000e0001"
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": id, "project_id": newProject, "title": "old"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": "0193a5e0-0000-7000-8000-0000000e0002", "project_id": newProject, "title": "new"}))

	res := decodeResult(t, env.send(t, "archiveItem", map[string]any{"item_id": id}))
	ev := env.lastEvent(t, "item.updated")
	var p struct {
		Changes map[string]struct{ From, To *string } `json:"changes"`
		Version int64                                 `json:"version"`
	}
	if err := json.Unmarshal(ev.Payload, &p); err != nil {
		t.Fatal(err)
	}
	if ch, ok := p.Changes["archived_at"]; !ok || ch.From != nil || ch.To == nil || len(p.Changes) != 1 || p.Version == 0 {
		t.Fatalf("item.updated = %s", ev.Payload)
	}
	// Archiving again is applied without an event.
	if again := decodeResult(t, env.send(t, "archiveItem", map[string]any{"item_id": id})); again.Seq != res.Seq {
		t.Fatalf("second archive = %+v", again)
	}

	titles, _ := queryTitles(t, env.query(t, env.token, "", map[string]any{}))
	if slices.Contains(titles, "old") || !slices.Contains(titles, "new") {
		t.Fatalf("default query = %v", titles)
	}
	titles, _ = queryTitles(t, env.query(t, env.token, "", map[string]any{"include_archived": true}))
	if !slices.Contains(titles, "old") {
		t.Fatalf("include_archived query = %v", titles)
	}

	// The item stays readable and changeable.
	rec := env.get("/v1/items/"+id, "Bearer "+env.token)
	var detail struct {
		Item struct {
			ArchivedAt *string `json:"archived_at"`
		} `json:"item"`
	}
	err := json.Unmarshal(rec.Body.Bytes(), &detail)
	if got := detail.Item.ArchivedAt; err != nil || rec.Code != http.StatusOK || got == nil || *got != *p.Changes["archived_at"].To {
		t.Fatalf("GET archived item = %d %s", rec.Code, rec.Body)
	}
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": id, "fields": map[string]any{"priority": 2}}))

	decodeResult(t, env.send(t, "unarchiveItem", map[string]any{"item_id": id}))
	ev = env.lastEvent(t, "item.updated")
	p.Changes = nil
	_ = json.Unmarshal(ev.Payload, &p)
	if ch := p.Changes["archived_at"]; ch.From == nil || ch.To != nil {
		t.Fatalf("unarchive item.updated = %s", ev.Payload)
	}
	titles, _ = queryTitles(t, env.query(t, env.token, "", map[string]any{}))
	if !slices.Contains(titles, "old") {
		t.Fatalf("restored item missing: %v", titles)
	}
	assertProblem(t, env.send(t, "archiveItem", map[string]any{"item_id": "0193a5e0-0000-7000-8000-0000000e0009"}), 404, "item.not_found")
}
