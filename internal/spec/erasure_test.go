package spec

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	server "github.com/meadowboard/server"
	"github.com/meadowboard/server/internal/domain"
)

const erasable = "text someone wrote"

// notText are the strings in payloads that look like free text in the
// schema but aren't: positions, emoji and commit hashes.
var notText = []string{"rank", "emoji", "sha"}

// TestErasePayload_LeavesNoText fills every text field the payload schemas
// allow and checks that erasing removes all of them, so that a new text
// field in an event can't be forgotten (specs/erasure.md).
func TestErasePayload_LeavesNoText(t *testing.T) {
	var doc map[string]any
	if err := yaml.Unmarshal(server.OpenAPI, &doc); err != nil {
		t.Fatal(err)
	}
	schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)
	payloads := schemas["Event"].(map[string]any)["x-meadowboard-event-payloads"].(map[string]any)
	covered := 0
	for eventType, ref := range payloads {
		kind, _, _ := strings.Cut(eventType, ".")
		if !slices.Contains([]string{"item", "comment", "attachment", "worklog", "proposal", "document", "project_update"}, kind) {
			continue
		}
		raw, err := json.Marshal(sample(schemas, map[string]any{"$ref": ref}, ""))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), erasable) {
			covered++
		}
		erased, err := domain.ErasePayload(eventType, raw)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(erased), erasable) {
			t.Errorf("%s keeps text after erasing: %s", eventType, erased)
		}

		// The same event inside a notification.
		n, _ := json.Marshal(map[string]any{"notification": map[string]any{"event": map[string]any{"type": eventType, "payload": json.RawMessage(raw)}}})
		if erased, err = domain.ErasePayload("notification.created", n); err != nil {
			t.Fatal(err)
		} else if strings.Contains(string(erased), erasable) {
			t.Errorf("notification.created keeps the text of %s: %s", eventType, erased)
		}
	}
	if covered < 10 {
		t.Fatalf("only %d event types had text: the test no longer reads the schemas", covered)
	}
}

// sample builds a value of a schema with every property set and every text
// field filled.
func sample(schemas map[string]any, s map[string]any, name string) any {
	if slices.Contains(notText, name) {
		return "x"
	}
	if ref, ok := s["$ref"].(string); ok {
		return sample(schemas, schemas[ref[strings.LastIndex(ref, "/")+1:]].(map[string]any), name)
	}
	for _, key := range []string{"oneOf", "anyOf"} {
		options, _ := s[key].([]any)
		for _, o := range options {
			if o := o.(map[string]any); o["type"] != "null" {
				return sample(schemas, o, name)
			}
		}
	}
	types := []any{s["type"]}
	if list, ok := s["type"].([]any); ok {
		types = list
	}
	switch {
	case slices.Contains(types, any("string")):
		if s["enum"] != nil || slices.Contains([]any{"uuid", "date", "date-time"}, s["format"]) {
			return "x"
		}
		return erasable
	case slices.Contains(types, any("object")):
		out := map[string]any{}
		props, _ := s["properties"].(map[string]any)
		for k, p := range props {
			out[k] = sample(schemas, p.(map[string]any), k)
		}
		switch extra := s["additionalProperties"].(type) {
		case map[string]any:
			out["any"] = sample(schemas, extra, "")
		case bool:
			if extra {
				out["any"] = erasable
			}
		case nil:
			if len(props) == 0 {
				out["any"] = erasable
			}
		}
		return out
	case slices.Contains(types, any("array")):
		return []any{sample(schemas, s["items"].(map[string]any), name)}
	case slices.Contains(types, any("boolean")):
		return true
	}
	return 1
}
