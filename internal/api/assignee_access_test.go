package api

import (
	"encoding/json"
	"testing"
)

// An assignee who could no longer see the item once it becomes restricted
// is unassigned, since nobody may hold an item they can't see.
func TestSetConfidential_UnassignsAnAssigneeWhoLosesAccess(t *testing.T) {
	env := newItemsEnv(t)
	env.withAgentClient(t, "items:read") // the agent may not read confidential items
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x", "assignee_actor_id": testAgentID}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "y", "assignee_actor_id": testHumanID}))

	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item1, "confidential": true, "embargo_until": nil}))
	if got := env.item(t, item1).Item.AssigneeActorID; got != nil {
		t.Fatalf("assignee = %v", *got)
	}
	var p itemUpdatedJSON
	_ = json.Unmarshal(env.lastEvent(t, "item.updated").Payload, &p)
	if c, ok := p.Changes["assignee_actor_id"]; !ok || c.From != testAgentID || c.To != nil || len(p.Changes) != 1 {
		t.Fatalf("changes = %+v", p.Changes)
	}

	// An assignee who keeps access stays.
	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item2, "confidential": true, "embargo_until": nil}))
	if got := env.item(t, item2).Item.AssigneeActorID; got == nil || *got != testHumanID {
		t.Fatalf("assignee = %v", got)
	}
}

func TestMoveItem_UnassignsAnAssigneeWhoCantSeeTheTarget(t *testing.T) {
	env := newItemsEnv(t)
	env.withAgentClient(t, "items:read")
	const private = "0193a5e0-0000-7000-8000-00000000f003"
	body := createProjectBody(2, private, "PRV")
	body["args"].(map[string]any)["visibility"] = "private"
	decodeResult(t, env.mutate(t, env.token, body))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x", "assignee_actor_id": testAgentID}))

	decodeResult(t, env.send(t, "moveItem", map[string]any{"item_id": item1, "project_id": private}))
	if got := env.item(t, item1).Item.AssigneeActorID; got != nil {
		t.Fatalf("assignee = %v", *got)
	}
	var p itemUpdatedJSON
	_ = json.Unmarshal(env.lastEvent(t, "item.updated").Payload, &p)
	if c, ok := p.Changes["assignee_actor_id"]; !ok || c.From != testAgentID || c.To != nil || p.Changes["project_id"].To != private {
		t.Fatalf("changes = %+v", p.Changes)
	}
}
