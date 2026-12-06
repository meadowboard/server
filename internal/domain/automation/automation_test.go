package automation

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestChanged(t *testing.T) {
	changes := `{"status_id":{"from":"a","to":"b"},"label_ids":{"added":["x"],"removed":[]},"priority":{"from":1,"to":2},
		"custom_fields":{"workspace":{"severity":{"from":null,"to":"high"}},"org.example.app":{"tier":{"from":1,"to":2}}}}`
	for _, tc := range []struct {
		changed string
		want    bool
	}{
		{"status", true},
		{"label", true},
		{"priority", true},
		{"assignee", false},
		{"cycle", false},
		{"release", false},
		{"parent", false},
		{"start_on", false},
		{"due_on", false},
		{"estimate", false},
		{"project", false},
		{"field:severity", true},
		{"field:tier", false}, // an app's field, not a workspace field
		{"field:budget", false},
		{"title", false},
		{"rank", false},
	} {
		if got := Changed(tc.changed, json.RawMessage(changes)); got != tc.want {
			t.Errorf("Changed(%q) = %v, want %v", tc.changed, got, tc.want)
		}
	}
	for changed, key := range map[string]string{"assignee": "assignee_actor_id", "cycle": "cycle_id", "release": "release_id",
		"parent": "parent_item_id", "start_on": "start_on", "due_on": "due_on", "estimate": "estimate", "project": "project_id"} {
		if !Changed(changed, json.RawMessage(`{"`+key+`":{"from":null,"to":"x"}}`)) {
			t.Errorf("Changed(%q) misses %s", changed, key)
		}
	}
	if Changed("field:severity", json.RawMessage(`{"status_id":{}}`)) || Changed("status", json.RawMessage(`not json`)) {
		t.Error("Changed matched without the field")
	}
}

func TestValidChanged(t *testing.T) {
	for changed, want := range map[string]bool{"status": true, "field:severity": true, "field:a_1": true,
		"field:": false, "field:Severity": false, "field:1a": false, "title": false, "": false, "status_id": false} {
		if got := ValidChanged(changed); got != want {
			t.Errorf("ValidChanged(%q) = %v", changed, got)
		}
	}
}

func TestCheckShape(t *testing.T) {
	long := make([]rune, MaxCommentLength+1)
	for i := range long {
		long[i] = 'a'
	}
	for _, tc := range []struct {
		name, args, want string // want is the pointer, or "" when valid
	}{
		{"setStatus", `{"item_id":"@item","status_id":"0193a5e0-0000-7000-8000-000000000001"}`, ""},
		{"assign", `{"item_id":"@item","assignee_actor_id":"@actor"}`, ""},
		{"assign", `{"item_id":"@item","assignee_actor_id":null}`, ""},
		{"addLabel", `{"item_id":"@item","label_id":"x"}`, ""},
		{"setCustomFieldValue", `{"item_id":"@item","app":"workspace","key":"owner","value":"@actor"}`, ""},
		{"updateItemFields", `{"item_id":"@item","fields":{"priority":2,"due_on":"2027-01-01"}}`, ""},
		{"addComment", `{"item_id":"@item","body_md":"Thanks, @actor and @item stay as text"}`, ""},
		{"createItem", `{"item_id":"@item"}`, "/name"},
		{"setStatus", `[]`, "/args"},
		{"setStatus", `{"status_id":"x"}`, "/args/item_id"},
		{"setStatus", `{"item_id":"0193a5e0-0000-7000-8000-000000000001","status_id":"x"}`, "/args/item_id"},
		{"setStatus", `{"item_id":"@item","status_id":"@actor"}`, "/args/status_id"},
		{"addLabel", `{"item_id":"@item","label_id":"@item"}`, "/args/label_id"},
		{"setCustomFieldValue", `{"item_id":"@item","app":"org.example.app","key":"k","value":1}`, "/args/app"},
		{"setCustomFieldValue", `{"item_id":"@item","app":"workspace","key":"k","value":["@actor"]}`, "/args/value/0"},
		{"updateItemFields", `{"item_id":"@item","fields":{"title":"x"}}`, "/args/fields/title"},
		{"updateItemFields", `{"item_id":"@item","fields":{"priority":"@actor"}}`, "/args/fields/priority"},
		{"addComment", `{"item_id":"@item","comment_id":"x","body_md":"hi"}`, "/args/comment_id"},
		{"addComment", `{"item_id":"@item","body_md":"` + string(long) + `"}`, "/args/body_md"},
	} {
		err := CheckShape(Action{Name: tc.name, Version: 1, Args: json.RawMessage(tc.args)})
		var se *ShapeError
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s %s: %v", tc.name, tc.args, err)
		case tc.want != "" && (!errors.As(err, &se) || se.Pointer != tc.want):
			t.Errorf("%s %s: %v, want error at %s", tc.name, tc.args, err, tc.want)
		}
	}
}

func TestSubstitute(t *testing.T) {
	for _, tc := range []struct {
		name, args, want string
	}{
		{"assign", `{"item_id":"@item","assignee_actor_id":"@actor"}`, `{"assignee_actor_id":"A","item_id":"I"}`},
		{"assign", `{"item_id":"@item","assignee_actor_id":"X"}`, `{"assignee_actor_id":"X","item_id":"I"}`},
		{"setCustomFieldValue", `{"item_id":"@item","app":"workspace","key":"k","value":"@actor"}`, `{"app":"workspace","item_id":"I","key":"k","value":"A"}`},
		{"addComment", `{"item_id":"@item","body_md":"@actor"}`, `{"body_md":"@actor","comment_id":"C","item_id":"I"}`},
		{"setStatus", `{"item_id":"@item","status_id":"S"}`, `{"item_id":"I","status_id":"S"}`},
	} {
		got, err := Substitute(Action{Name: tc.name, Version: 1, Args: json.RawMessage(tc.args)}, "I", "A", "C")
		if err != nil || string(got) != tc.want {
			t.Errorf("%s: %s, %v; want %s", tc.name, got, err, tc.want)
		}
	}
}

func TestDeriveID(t *testing.T) {
	event := uuid.MustParse("0193a5e0-1234-7abc-8def-000000000001")
	auto := uuid.MustParse("0193a5e0-0000-7000-8000-0000000000a1")
	other := uuid.MustParse("0193a5e0-0000-7000-8000-0000000000a2")
	a := DeriveID(PurposeMutation, event, auto, 0)
	if a.Version() != 7 || a.Variant() != uuid.RFC4122 {
		t.Fatalf("%s is not a UUIDv7", a)
	}
	if a.Time() != event.Time() {
		t.Errorf("timestamp %v, want the event's %v", a.Time(), event.Time())
	}
	if DeriveID(PurposeMutation, event, auto, 0) != a {
		t.Error("not stable")
	}
	seen := map[uuid.UUID]bool{a: true}
	for _, id := range []uuid.UUID{
		DeriveID(PurposeMutation, event, auto, 1),
		DeriveID(PurposeComment, event, auto, 0),
		DeriveID(PurposeMutation, event, other, 0),
		DeriveID(PurposeMutation, uuid.MustParse("0193a5e0-1234-7abc-8def-000000000002"), auto, 0),
	} {
		if seen[id] {
			t.Errorf("%s repeats", id)
		}
		seen[id] = true
	}
}
