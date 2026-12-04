package api

import (
	"encoding/json"
	"testing"
)

const (
	release1 = "0193a5e0-0000-7000-8000-00000000f801"
	release2 = "0193a5e0-0000-7000-8000-00000000f802"
	release3 = "0193a5e0-0000-7000-8000-00000000f803"
)

func TestReleases_CreateUpdateDelete(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createRelease", map[string]any{
		"release_id": release1, "project_id": newProject, "name": " 1.0 ", "description_md": "First <b>cut</b>", "target_on": "2027-04-01",
	}))
	env.lastEvent(t, "release.created")
	d := env.workflow(t)
	if len(d.Releases) != 1 || d.Releases[0].Name != "1.0" || d.Releases[0].DescriptionMD != "First cut" ||
		d.Releases[0].TargetOn == nil || *d.Releases[0].TargetOn != "2027-04-01" || d.Releases[0].StartsOn != nil || d.Releases[0].ReleasedAt != nil {
		t.Fatalf("releases = %+v", d.Releases)
	}

	decodeResult(t, env.send(t, "updateRelease", map[string]any{"release_id": release1, "fields": map[string]any{"name": "1.0.0", "starts_on": "2027-03-01", "target_on": nil}}))
	var p struct {
		Changes map[string]struct{ From, To any } `json:"changes"`
		Version int64                             `json:"version"`
	}
	_ = json.Unmarshal(env.lastEvent(t, "release.updated").Payload, &p)
	if p.Changes["name"].To != "1.0.0" || p.Changes["starts_on"].To != "2027-03-01" || p.Changes["target_on"].From != "2027-04-01" || p.Changes["target_on"].To != nil || p.Version != 2 {
		t.Fatalf("payload = %+v", p)
	}

	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x", "release_id": release1}))
	if it := env.item(t, item1).Item; it.ReleaseID == nil || *it.ReleaseID != release1 {
		t.Fatalf("item = %+v", it)
	}
	decodeResult(t, env.send(t, "deleteRelease", map[string]any{"release_id": release1}))
	if it := env.item(t, item1).Item; it.ReleaseID != nil || it.Version != 1 {
		t.Fatalf("item after release delete = %+v", it)
	}
	env.lastEvent(t, "release.deleted")
	// Deleting it again is applied without an event.
	if res := decodeResult(t, env.send(t, "deleteRelease", map[string]any{"release_id": release1})); res.Status != "applied" {
		t.Fatalf("second delete = %+v", res)
	}
}

func TestReleases_Rejections(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	decodeResult(t, env.send(t, "createRelease", map[string]any{"release_id": release1, "project_id": newProject, "name": "1.0", "starts_on": "2027-03-01"}))
	decodeResult(t, env.send(t, "createRelease", map[string]any{"release_id": release2, "project_id": otherProj, "name": "1.0"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x"}))

	tests := []struct {
		name     string
		mutation string
		args     map[string]any
		status   int
		reason   string
	}{
		{"name taken, ignoring case", "createRelease", map[string]any{"release_id": release3, "project_id": newProject, "name": "1.0"}, 422, "release.name_taken"},
		{"target before start", "createRelease", map[string]any{"release_id": release3, "project_id": newProject, "name": "2.0", "starts_on": "2027-03-02", "target_on": "2027-03-01"}, 422, "release.dates_invalid"},
		{"target before current start", "updateRelease", map[string]any{"release_id": release1, "fields": map[string]any{"target_on": "2027-02-01"}}, 422, "release.dates_invalid"},
		{"unknown release", "updateRelease", map[string]any{"release_id": release3, "fields": map[string]any{"name": "x"}}, 404, "release.not_found"},
		{"item in another project's release", "updateItemFields", map[string]any{"item_id": item1, "fields": map[string]any{"release_id": release2}}, 422, "release.not_in_project"},
		{"create item in another project's release", "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "y", "release_id": release2}, 422, "release.not_in_project"},
		{"move to another project's release", "shipRelease", map[string]any{"release_id": release1, "move_unfinished_to": release2}, 422, "release.target_invalid"},
		{"move to itself", "shipRelease", map[string]any{"release_id": release1, "move_unfinished_to": release1}, 422, "release.target_invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.send(t, tt.mutation, tt.args), tt.status, tt.reason)
		})
	}
}

func TestReleases_ShipMovesUnfinishedItems(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createRelease", map[string]any{"release_id": release1, "project_id": newProject, "name": "1.0"}))
	decodeResult(t, env.send(t, "createRelease", map[string]any{"release_id": release2, "project_id": newProject, "name": "1.1"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "done", "release_id": release1, "status_id": env.statuses["done"]}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "open", "release_id": release1}))

	decodeResult(t, env.send(t, "shipRelease", map[string]any{"release_id": release1, "move_unfinished_to": release2}))
	if it := env.item(t, item1).Item; it.ReleaseID == nil || *it.ReleaseID != release1 {
		t.Fatalf("done item = %+v, want it to stay in the shipped release", it)
	}
	if it := env.item(t, item2).Item; it.ReleaseID == nil || *it.ReleaseID != release2 || it.Version != 2 {
		t.Fatalf("open item = %+v, want it moved to the next release", it)
	}
	var p struct {
		Changes map[string]struct{ From, To any } `json:"changes"`
	}
	_ = json.Unmarshal(env.lastEvent(t, "release.updated").Payload, &p)
	if p.Changes["released_at"].From != nil || p.Changes["released_at"].To == nil {
		t.Fatalf("release.updated = %+v", p)
	}
	d := env.workflow(t)
	// Unreleased releases come first.
	if len(d.Releases) != 2 || d.Releases[0].ID != release2 || d.Releases[1].ReleasedAt == nil {
		t.Fatalf("releases = %+v", d.Releases)
	}

	// Shipping again is a no-op, and a shipped release can't take items.
	if res := decodeResult(t, env.send(t, "shipRelease", map[string]any{"release_id": release1})); res.Status != "applied" {
		t.Fatalf("ship again = %+v", res)
	}
	assertProblem(t, env.send(t, "shipRelease", map[string]any{"release_id": release2, "move_unfinished_to": release1}), 422, "release.target_invalid")

	// Reopening clears released_at and leaves the items alone.
	decodeResult(t, env.send(t, "reopenRelease", map[string]any{"release_id": release1}))
	if d := env.workflow(t); d.Releases[0].ReleasedAt != nil || d.Releases[1].ReleasedAt != nil {
		t.Fatalf("releases after reopen = %+v", d.Releases)
	}
	if it := env.item(t, item2).Item; *it.ReleaseID != release2 {
		t.Fatalf("open item after reopen = %+v", it)
	}

	// Shipping with null takes unfinished items out of any release.
	decodeResult(t, env.send(t, "shipRelease", map[string]any{"release_id": release2, "move_unfinished_to": nil}))
	if it := env.item(t, item2).Item; it.ReleaseID != nil {
		t.Fatalf("open item = %+v, want no release", it)
	}
}

func TestReleases_MoveItemClearsRelease(t *testing.T) {
	env := newItemsEnv(t)
	env.withWorkflow(t)
	decodeResult(t, env.send(t, "createRelease", map[string]any{"release_id": release1, "project_id": newProject, "name": "1.0"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x", "release_id": release1}))
	decodeResult(t, env.send(t, "moveItem", map[string]any{"item_id": item1, "project_id": otherProj}))
	if it := env.item(t, item1).Item; it.ReleaseID != nil {
		t.Fatalf("moved item = %+v", it)
	}
}
