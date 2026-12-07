package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestMutations_ListTheirPolicies(t *testing.T) {
	env := newItemsEnv(t)
	reader := env.issue(t, testHumanID, "", "items:read")
	rec := env.get("/v1/mutations", "Bearer "+reader)
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Mutations []struct {
			Name       string   `json:"name"`
			Versions   []int    `json:"versions"`
			Scopes     []string `json:"scopes"`
			Actors     []string `json:"actors"`
			Risk       string   `json:"risk"`
			Proposable bool     `json:"proposable"`
			Config     *struct {
				Kind       string `json:"kind"`
				Op         string `json:"op"`
				Reversible bool   `json:"reversible"`
			} `json:"config"`
		} `json:"mutations"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	byName := map[string]int{}
	for i, m := range out.Mutations {
		if i > 0 && out.Mutations[i-1].Name >= m.Name {
			t.Fatalf("not sorted by name at %s", m.Name)
		}
		byName[m.Name] = i
	}
	comment := out.Mutations[byName["addComment"]]
	if comment.Risk != "low" || len(comment.Scopes) != 1 || comment.Scopes[0] != "comments:write" || comment.Config != nil ||
		len(comment.Versions) == 0 || len(comment.Actors) != 3 {
		t.Fatalf("addComment = %+v", comment)
	}
	if watch := out.Mutations[byName["watchItem"]]; len(watch.Actors) != 1 || watch.Actors[0] != "human" {
		t.Fatalf("watchItem = %+v", watch)
	}
	if label := out.Mutations[byName["createLabel"]]; label.Config == nil || label.Config.Kind != "label" || label.Config.Op != "create" {
		t.Fatalf("createLabel = %+v", label)
	}
	if status := out.Mutations[byName["deleteStatus"]]; status.Risk != "high" || status.Config == nil || status.Config.Reversible {
		t.Fatalf("deleteStatus = %+v", status)
	}
	if rec := env.get("/v1/mutations", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("signed out = %d", rec.Code)
	}
}
