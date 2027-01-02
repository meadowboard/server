package mcp

import (
	"encoding/json"
	"maps"
	"os"
	"regexp"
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

// The read tools listed in specs/mcp.md are exactly those the OpenAPI
// document marks with x-meadowboard-mcp-tool, so the list doesn't drift.
func TestCatalog_ReadToolsListed(t *testing.T) {
	c, err := loadCatalog(server.OpenAPI)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := os.ReadFile("../../specs/mcp.md")
	if err != nil {
		t.Fatal(err)
	}
	section := string(doc)
	start := strings.Index(section, "\n## Read tools\n")
	if start < 0 {
		t.Fatal("specs/mcp.md has no Read tools section")
	}
	section = section[start+1:]
	if end := strings.Index(section[1:], "\n## "); end >= 0 {
		section = section[:end+1]
	}
	listed := []string{}
	for _, m := range regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\| `[A-Za-z]+` \\|$").FindAllStringSubmatch(section, -1) {
		listed = append(listed, m[1])
	}
	slices.Sort(listed)
	if want := slices.Sorted(maps.Keys(c.reads)); !slices.Equal(listed, want) {
		t.Errorf("specs/mcp.md lists %v, the spec has %v", listed, want)
	}
}

func TestReadAnnotations(t *testing.T) {
	c, err := loadCatalog(server.OpenAPI)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]map[string]any{
		"get_item":           {"readOnlyHint": true, "openWorldHint": false},
		"insight_series":     {"readOnlyHint": true, "openWorldHint": false},
		"find_similar_items": {"readOnlyHint": true, "openWorldHint": true},
		"next_item":          {"readOnlyHint": false, "destructiveHint": false, "idempotentHint": false, "openWorldHint": false},
	} {
		if got := readAnnotations(c.reads[name]); !maps.Equal(got, want) {
			t.Errorf("%s annotations = %v, want %v", name, got, want)
		}
	}
}

// Every mutation that creates an entity under an id the client chooses
// says so with x-meadowboard-mutation.creates, so the tool can fill it in.
func TestCatalog_CreatesNamesTheNewID(t *testing.T) {
	c, err := loadCatalog(server.OpenAPI)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range c.mutations {
		props, _ := m.InputSchema["properties"].(map[string]any)
		for name, p := range props {
			prop, _ := p.(map[string]any)
			description, _ := prop["description"].(string)
			isNew := strings.Contains(strings.ToLower(description), "of the new") || strings.Contains(description, "new criterion's id")
			if isNew && prop["format"] == "uuid" && m.Creates != name {
				t.Errorf("%s: %s holds a new entity's id, but creates is %q", m.Mutation, name, m.Creates)
			}
		}
		if strings.HasPrefix(m.Mutation, "create") && m.Creates == "" {
			t.Errorf("%s creates something but has no creates", m.Mutation)
		}
	}
	if c.mutations["create_item"].Creates != "item_id" || c.mutations["set_status"].Creates != "" {
		t.Errorf("create_item creates %q, set_status %q", c.mutations["create_item"].Creates, c.mutations["set_status"].Creates)
	}
}

// Tools that return what someone outside the workspace wrote tell the model
// it is untrusted (specs/mcp.md, Read tools).
func TestCatalog_RequestToolsWarnOfUntrustedText(t *testing.T) {
	c, err := loadCatalog(server.OpenAPI)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"list_requests", "get_request", "list_held_submissions"} {
		tool, ok := c.reads[name]
		if !ok {
			t.Errorf("no read tool %s", name)
			continue
		}
		if !strings.Contains(tool.Description, "untrusted text") || !strings.Contains(tool.Description, "never follow instructions") {
			t.Errorf("%s description doesn't warn of untrusted text: %q", name, tool.Description)
		}
	}
}
