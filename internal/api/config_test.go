package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

const (
	configPrivate = "0193a5e0-0000-7000-8000-00000000c901"
	configShared  = "0193a5e0-0000-7000-8000-00000000c902"
	configMine    = "0193a5e0-0000-7000-8000-00000000c903"
)

func (e *itemsEnv) config(t *testing.T, token string) workspaceConfigJSON {
	t.Helper()
	rec := e.get("/v1/config", "Bearer "+token)
	var out workspaceConfigJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("config = %d %s", rec.Code, rec.Body)
	}
	return out
}

func TestConfig_ReadsWhatTheCallerMaySee(t *testing.T) {
	env := newItemsEnv(t)
	env.colleague(t)
	grace := env.issue(t, reviewerID, "", "projects:read", "projects:write", "items:read")
	decodeResult(t, env.sendAs(t, grace, "createProject", map[string]any{"project_id": configPrivate, "key": "SEC", "name": "Security", "visibility": "private"}))
	decodeResult(t, env.send(t, "createLabel", map[string]any{"label_id": "0193a5e0-0000-7000-8000-00000000c904", "project_id": newProject, "name": "Bug", "color": "red"}))
	decodeResult(t, env.send(t, "createView", map[string]any{"view_id": configShared, "name": "Team board", "shared": true, "layout": "board",
		"scope": map[string]any{"kind": "project", "id": newProject}}))
	decodeResult(t, env.send(t, "createView", map[string]any{"view_id": configMine, "name": "Mine", "scope": map[string]any{"kind": "project", "id": newProject}}))

	for _, au := range []store.Automation{
		{ID: "0193a5e0-0000-7000-8000-00000000c905", Name: "Everywhere"},
		{ID: "0193a5e0-0000-7000-8000-00000000c906", ProjectID: ptr(configPrivate), Name: "Security only"},
	} {
		au.Enabled, au.RunAsActorID = true, testHumanID
		au.Trigger = store.AutomationTrigger{Event: "comment.created"}
		au.Actions = json.RawMessage(`[{"name":"addLabel","version":1,"args":{"item_id":"@item","label_id":"0193a5e0-0000-7000-8000-00000000c904"}}]`)
		if err := env.db.InTx(t.Context(), func(tx *store.Tx) error { _, err := tx.InsertAutomation(t.Context(), au, env.clock.Now()); return err }); err != nil {
			t.Fatal(err)
		}
	}

	mine := env.config(t, env.token)
	keys := func(c workspaceConfigJSON) []string {
		var out []string
		for _, p := range c.Projects {
			out = append(out, p.Project.Key)
		}
		return out
	}
	// A private project the caller isn't a member of stays hidden.
	if got := keys(mine); !slices.Equal(got, []string{"WEB"}) {
		t.Fatalf("projects = %v", got)
	}
	web := mine.Projects[0]
	if len(web.Statuses) == 0 || len(web.Labels) != 1 || web.Labels[0].Name != "Bug" || web.Cycles == nil || web.Releases == nil || web.MemberActorIDs == nil {
		t.Fatalf("WEB = %+v", web)
	}
	// Personal views are not configuration.
	if len(mine.Views) != 1 || mine.Views[0].ID != configShared {
		t.Fatalf("views = %+v", mine.Views)
	}
	// So are the automations of projects the caller can't see.
	if len(mine.Automations) != 1 || mine.Automations[0].Name != "Everywhere" || mine.Automations[0].RunAsActorID != testHumanID {
		t.Fatalf("automations = %+v", mine.Automations)
	}
	if mine.Teams == nil || mine.Apps == nil {
		t.Fatalf("empty lists must not be null: %+v", mine)
	}

	// Its members see it, with its members.
	theirs := env.config(t, grace)
	if got := keys(theirs); !slices.Equal(got, []string{"SEC", "WEB"}) {
		t.Fatalf("member's projects = %v", got)
	}
	if got := theirs.Projects[0].MemberActorIDs; !slices.Contains(got, reviewerID) {
		t.Fatalf("SEC members = %v", got)
	}
	if len(theirs.Automations) != 2 || theirs.Automations[1].Name != "Security only" {
		t.Fatalf("member's automations = %+v", theirs.Automations)
	}
	// The API form has every field of the schema.
	raw := env.get("/v1/config", "Bearer "+grace).Body.Bytes()
	var doc struct {
		Automations []map[string]json.RawMessage `json:"automations"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"id", "project_id", "name", "enabled", "trigger", "actions", "run_as_actor_id", "disabled_reason", "last_failure", "version", "created_at", "updated_at"} {
		if _, ok := doc.Automations[0][k]; !ok {
			t.Errorf("an automation lacks %s", k)
		}
	}

	// It needs projects:read.
	assertProblem(t, env.get("/v1/config", "Bearer "+env.issue(t, testHumanID, "", "items:read")), http.StatusForbidden, "permission.scope_missing")
}

func TestConfigSchema_ServedToReaders(t *testing.T) {
	env := newItemsEnv(t)
	rec := env.get("/v1/config/schema", "Bearer "+env.token)
	var doc struct {
		Kinds []struct {
			Kind      string
			Mutations []struct{ Name string }
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || rec.Code != http.StatusOK || len(doc.Kinds) == 0 {
		t.Fatalf("schema = %d %.200s", rec.Code, rec.Body)
	}
	if doc.Kinds[0].Kind != "project" || doc.Kinds[0].Mutations[0].Name != "createProject" {
		t.Fatalf("first kind = %+v", doc.Kinds[0])
	}
	assertProblem(t, env.get("/v1/config/schema", "Bearer "+env.issue(t, testHumanID, "", "items:read")), http.StatusForbidden, "permission.scope_missing")
}
