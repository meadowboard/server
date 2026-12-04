package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
)

type workspaceSnapshotJSON struct {
	Teams []struct {
		ID string `json:"id"`
	} `json:"teams"`
	Views []struct {
		ID string `json:"id"`
	} `json:"views"`
	Favorites []favoriteJSON `json:"favorites"`
}

func (e *itemsEnv) workspaceSnapshot(t *testing.T, token, scope string) (teams, views, favorites []string) {
	t.Helper()
	rec := e.get("/v1/sync/snapshot?scope="+scope, "Bearer "+token)
	var s workspaceSnapshotJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil || rec.Code != http.StatusOK || s.Teams == nil || s.Views == nil || s.Favorites == nil {
		t.Fatalf("snapshot = %d %s", rec.Code, rec.Body)
	}
	for _, x := range s.Teams {
		teams = append(teams, x.ID)
	}
	for _, x := range s.Views {
		views = append(views, x.ID)
	}
	for _, f := range s.Favorites {
		favorites = append(favorites, f.Kind+":"+f.ID)
	}
	slices.Sort(views)
	return teams, views, favorites
}

func TestSyncSnapshot_TeamsViewsAndFavorites(t *testing.T) {
	env := newItemsEnv(t)
	const viewProject = "0193a5e0-0000-7000-8000-00000000c003"
	const elsewhere = "0193a5e0-0000-7000-8000-00000000a0ff"
	decodeResult(t, env.mutate(t, env.token, createProjectBody(90, elsewhere, "OPS")))
	decodeResult(t, env.send(t, "createTeam", map[string]any{"team_id": teamWeb, "key": "WEB", "name": "Web"}))
	decodeResult(t, env.send(t, "createView", map[string]any{"view_id": viewMine, "name": "Mine", "scope": map[string]any{"kind": "workspace"}}))
	decodeResult(t, env.send(t, "createView", map[string]any{"view_id": viewShared, "name": "Team", "shared": true, "scope": map[string]any{"kind": "team", "id": teamWeb}}))
	decodeResult(t, env.send(t, "createView", map[string]any{"view_id": viewProject, "name": "Ops", "shared": true, "scope": map[string]any{"kind": "project", "id": elsewhere}}))
	decodeResult(t, env.send(t, "setFavorites", map[string]any{"favorites": []map[string]string{{"kind": "team", "id": teamWeb}, {"kind": "view", "id": viewMine}}}))

	// Views of projects outside the snapshot are left out.
	teams, views, favorites := env.workspaceSnapshot(t, env.token, newProject)
	if !slices.Equal(teams, []string{teamWeb}) || !slices.Equal(views, []string{viewMine, viewShared}) ||
		!slices.Equal(favorites, []string{"team:" + teamWeb, "view:" + viewMine}) {
		t.Fatalf("snapshot = %v %v %v", teams, views, favorites)
	}
	if _, views, _ := env.workspaceSnapshot(t, env.token, newProject+","+elsewhere); !slices.Equal(views, []string{viewMine, viewShared, viewProject}) {
		t.Fatalf("views with both projects = %v", views)
	}
	// Someone else sees shared views but not the personal one, and has no
	// favourites.
	grace := env.colleague(t)
	if _, views, favorites := env.workspaceSnapshot(t, grace, newProject); !slices.Equal(views, []string{viewShared}) || len(favorites) != 0 {
		t.Fatalf("colleague = %v %v", views, favorites)
	}
}
