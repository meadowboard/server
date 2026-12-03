package mcp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	server "github.com/meadowboard/server"
)

func TestCatalog_FromTheSpec(t *testing.T) {
	c, err := loadCatalog(server.OpenAPI)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"whoami", "list_items", "get_item", "get_item_by_ref", "search_items", "get_agent_stats", "list_events", "find_similar_items"} {
		if c.reads[name] == nil {
			t.Errorf("read tool %s missing", name)
		}
	}
	if got := c.reads["get_item"]; got == nil || got.Method != "GET" || got.Path != "/items/{itemId}" || !slices.Contains(anySlice(toAny(got.InputSchema["required"])), "itemId") {
		t.Errorf("get_item = %+v", got)
	}
	if got := c.reads["find_similar_items"]; got == nil || len(got.Body) == 0 {
		t.Errorf("find_similar_items takes no body: %+v", got)
	}
	set := c.mutations["set_status"]
	if set == nil || set.Mutation != "setStatus" || set.Version < 1 || !set.Proposable || !slices.Contains(set.Scopes, "items:write") {
		t.Fatalf("set_status = %+v", set)
	}
	props, _ := set.InputSchema["properties"].(map[string]any)
	for _, p := range []string{"item_id", "status_id", "base_item_version", "evidence", "client_mutation_id"} {
		if _, ok := props[p]; !ok {
			t.Errorf("set_status input lacks %s", p)
		}
	}
	if c.mutations["create_agent"] == nil || slices.Contains(c.mutations["create_agent"].Actors, "agent") {
		t.Errorf("create_agent must exist and not be open to agents: %+v", c.mutations["create_agent"])
	}
	// Every schema is resolved inline and is valid JSON.
	for name, tool := range c.reads {
		assertResolved(t, name, tool.InputSchema)
		assertResolved(t, name, tool.OutputSchema)
	}
	for name, tool := range c.mutations {
		assertResolved(t, name, tool.InputSchema)
	}
	assertResolved(t, "MutationResult", c.mutationResult)
}

func toAny(v any) any {
	if s, ok := v.([]string); ok {
		out := make([]any, len(s))
		for i, x := range s {
			out[i] = x
		}
		return out
	}
	return v
}

func assertResolved(t *testing.T, name string, schema map[string]any) {
	t.Helper()
	raw, err := json.Marshal(schema)
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return
	}
	if strings.Contains(string(raw), `"$ref"`) || strings.Contains(string(raw), `"x-meadowboard`) {
		t.Errorf("%s: schema still has references or extensions: %.200s", name, raw)
	}
}

func TestSnake(t *testing.T) {
	for in, want := range map[string]string{"setStatus": "set_status", "createItem": "create_item", "assign": "assign", "updateItemFields": "update_item_fields"} {
		if got := snake(in); got != want {
			t.Errorf("snake(%q) = %q, want %q", in, got, want)
		}
	}
}
