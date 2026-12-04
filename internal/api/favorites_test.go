package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
)

func (e *itemsEnv) favorites(t *testing.T, token string) []string {
	t.Helper()
	var out struct {
		Favorites []struct{ Kind, ID string }
	}
	rec := e.get("/v1/favorites", "Bearer "+token)
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("favorites = %d %s", rec.Code, rec.Body)
	}
	list := []string{}
	for _, f := range out.Favorites {
		list = append(list, f.Kind+":"+f.ID)
	}
	return list
}

func TestFavorites(t *testing.T) {
	env := newItemsEnv(t)
	decodeResult(t, env.send(t, "createTeam", map[string]any{"team_id": teamWeb, "key": "WEB", "name": "Web"}))
	decodeResult(t, env.send(t, "createView", map[string]any{"view_id": viewMine, "name": "Mine", "scope": map[string]any{"kind": "workspace"}}))
	if list := env.favorites(t, env.token); len(list) != 0 {
		t.Fatalf("new favorites = %v", list)
	}
	set := func(favs ...[2]string) map[string]any {
		list := []map[string]string{}
		for _, f := range favs {
			list = append(list, map[string]string{"kind": f[0], "id": f[1]})
		}
		return map[string]any{"favorites": list}
	}
	decodeResult(t, env.send(t, "setFavorites", set([2]string{"view", viewMine}, [2]string{"project", newProject}, [2]string{"team", teamWeb})))
	env.lastEvent(t, "favorites.changed")
	want := []string{"view:" + viewMine, "project:" + newProject, "team:" + teamWeb}
	if list := env.favorites(t, env.token); !slices.Equal(list, want) {
		t.Fatalf("favorites = %v", list)
	}
	// A deleted target drops out of the list.
	decodeResult(t, env.send(t, "deleteView", map[string]any{"view_id": viewMine}))
	if list := env.favorites(t, env.token); !slices.Equal(list, want[1:]) {
		t.Fatalf("after delete = %v", list)
	}
	assertProblem(t, env.send(t, "setFavorites", set([2]string{"project", newProject}, [2]string{"project", newProject})), 400, "mutation.args_invalid")
	assertProblem(t, env.send(t, "setFavorites", set([2]string{"view", viewMine})), 422, "favorite.not_found")
	decodeResult(t, env.send(t, "setFavorites", set()))
	if list := env.favorites(t, env.token); len(list) != 0 {
		t.Fatalf("cleared = %v", list)
	}
	// Agents have no favourites.
	agent := env.issue(t, testAgentID, testHumanID, "items:read")
	assertProblem(t, env.get("/v1/favorites", "Bearer "+agent), 403, "permission.denied")
}
