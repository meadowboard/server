package domain

import (
	"encoding/json"
	"testing"
)

func TestSupersedes(t *testing.T) {
	c := func(name, args string) ProposedChange { return ProposedChange{Name: name, Args: json.RawMessage(args)} }
	tests := []struct {
		name         string
		newer, older ProposedChange
		want         bool
	}{
		{"same status change", c("setStatus", `{"item_id":"i","status_id":"b"}`), c("setStatus", `{"item_id":"i","status_id":"a"}`), true},
		{"assign", c("assign", `{"assignee_actor_id":null}`), c("assign", `{"assignee_actor_id":"x"}`), true},
		{"delete after move", c("deleteItem", `{}`), c("moveItem", `{}`), false},
		{"another mutation", c("assign", `{}`), c("setStatus", `{}`), false},
		{"labels add up", c("addLabel", `{"label_id":"a"}`), c("addLabel", `{"label_id":"b"}`), false},
		{"comments add up", c("addComment", `{}`), c("addComment", `{}`), false},
		{"creates never", c("createItem", `{}`), c("createItem", `{}`), false},
		{"fields covered", c("updateItemFields", `{"fields":{"title":"b","priority":1}}`), c("updateItemFields", `{"fields":{"title":"a"}}`), true},
		{"fields not covered", c("updateItemFields", `{"fields":{"title":"b"}}`), c("updateItemFields", `{"fields":{"title":"a","priority":1}}`), false},
		{"other field", c("updateItemFields", `{"fields":{"priority":1}}`), c("updateItemFields", `{"fields":{"title":"a"}}`), false},
		{"same custom field", c("setCustomFieldValue", `{"app":"f","key":"k","value":2}`), c("setCustomFieldValue", `{"app":"f","key":"k","value":1}`), true},
		{"other custom field", c("setCustomFieldValue", `{"app":"f","key":"j","value":2}`), c("setCustomFieldValue", `{"app":"f","key":"k","value":1}`), false},
		{"other app", c("setCustomFieldValue", `{"app":"g","key":"k"}`), c("setCustomFieldValue", `{"app":"f","key":"k"}`), false},
		{"same comment", c("editComment", `{"comment_id":"c","body_md":"b"}`), c("editComment", `{"comment_id":"c","body_md":"a"}`), true},
		{"other comment", c("editComment", `{"comment_id":"d"}`), c("editComment", `{"comment_id":"c"}`), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Supersedes(tt.newer, tt.older); got != tt.want {
				t.Fatalf("Supersedes = %v, want %v", got, tt.want)
			}
		})
	}
}
