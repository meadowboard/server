// Package automation holds the pure rules of automations
// (specs/automations.md): which field a trigger's changed names, where the
// placeholders @item and @actor may stand, how they are replaced, and the
// ids a run derives so that a retry never applies an action twice.
package automation

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// The trigger events and placeholders of specs/automations.md.
const (
	EventItemCreated    = "item.created"
	EventItemUpdated    = "item.updated"
	EventCommentCreated = "comment.created"

	Item  = "@item"
	Actor = "@actor"

	// MaxActions is how many actions an automation may have.
	MaxActions = 5
	// MaxPerScope is how many automations the workspace-wide scope and
	// each project may have, disabled ones included.
	MaxPerScope = 50
	// MaxCommentLength is the longest body_md of an addComment action.
	MaxCommentLength = 2000
)

// Trigger is what starts an automation.
type Trigger struct {
	Event   string          `json:"event"`
	Changed string          `json:"changed,omitempty"`
	Filter  json.RawMessage `json:"filter,omitempty"`
}

// Action is one mutation an automation runs.
type Action struct {
	Name    string          `json:"name"`
	Version int             `json:"version"`
	Args    json.RawMessage `json:"args"`
}

// changedKeys maps the names changed accepts to their key in an
// item.updated event's payload.changes.
var changedKeys = map[string]string{
	"status":   "status_id",
	"assignee": "assignee_actor_id",
	"priority": "priority",
	"label":    "label_ids",
	"cycle":    "cycle_id",
	"release":  "release_id",
	"parent":   "parent_item_id",
	"start_on": "start_on",
	"due_on":   "due_on",
	"estimate": "estimate",
	"project":  "project_id",
}

// fieldPrefix starts a changed that names a workspace custom field.
const fieldPrefix = "field:"

// ValidChanged reports whether changed names a field a trigger can watch.
func ValidChanged(changed string) bool {
	if key, ok := strings.CutPrefix(changed, fieldPrefix); ok {
		return validFieldKey(key)
	}
	_, ok := changedKeys[changed]
	return ok
}

func validFieldKey(key string) bool {
	if key == "" || len(key) > 32 || key[0] < 'a' || key[0] > 'z' {
		return false
	}
	for _, c := range key {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

// Changed reports whether an item.updated event's payload.changes holds
// the field changed names. It reads nothing but the event.
func Changed(changed string, changes json.RawMessage) bool {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(changes, &top); err != nil {
		return false
	}
	if key, ok := strings.CutPrefix(changed, fieldPrefix); ok {
		var custom map[string]map[string]json.RawMessage
		if err := json.Unmarshal(top["custom_fields"], &custom); err != nil {
			return false
		}
		_, ok := custom["workspace"][key]
		return ok
	}
	key, ok := changedKeys[changed]
	if !ok {
		return false
	}
	_, ok = top[key]
	return ok
}

// actionNames are the mutations an action may name.
var actionNames = []string{"setStatus", "assign", "addLabel", "removeLabel", "setCustomFieldValue", "updateItemFields", "addComment"}

// ValidActionName reports whether name is a mutation an action may run.
func ValidActionName(name string) bool { return slices.Contains(actionNames, name) }

// itemFieldsAllowed are the fields an updateItemFields action may set.
var itemFieldsAllowed = []string{"priority", "cycle_id", "release_id", "start_on", "due_on", "estimate"}

// ShapeError is a rule of specs/automations.md, Actions, that an action
// breaks. Pointer is relative to the action, such as /args/item_id.
type ShapeError struct{ Pointer string }

func (e *ShapeError) Error() string { return "automation: invalid action at " + e.Pointer }

// CheckShape checks the rules of an action that don't depend on the
// workspace: the name, item_id, where "@actor" may stand, the fields of
// updateItemFields, the namespace of setCustomFieldValue, and the length
// of a comment. Args that aren't a JSON object are an error at /args.
func CheckShape(a Action) error {
	if !ValidActionName(a.Name) {
		return &ShapeError{"/name"}
	}
	var args map[string]json.RawMessage
	if err := json.Unmarshal(a.Args, &args); err != nil || args == nil {
		return &ShapeError{"/args"}
	}
	if s, ok := stringValue(args["item_id"]); !ok || s != Item {
		return &ShapeError{"/args/item_id"}
	}
	if a.Name == "addComment" {
		if _, ok := args["comment_id"]; ok {
			return &ShapeError{"/args/comment_id"}
		}
		if body, ok := stringValue(args["body_md"]); ok && len([]rune(body)) > MaxCommentLength {
			return &ShapeError{"/args/body_md"}
		}
	}
	if a.Name == "setCustomFieldValue" {
		if app, ok := stringValue(args["app"]); !ok || app != "workspace" {
			return &ShapeError{"/args/app"}
		}
	}
	if a.Name == "updateItemFields" {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(args["fields"], &fields); err == nil {
			for _, k := range slices.Sorted(maps.Keys(fields)) {
				if !slices.Contains(itemFieldsAllowed, k) {
					return &ShapeError{"/args/fields/" + k}
				}
			}
		}
	}
	// "@actor" and "@item" stand only where the rules allow, and only as
	// whole values.
	return checkPlaceholders(a.Name, "/args", a.Args)
}

// actorAllowed are the args, by mutation, that may be "@actor".
var actorAllowed = map[string]string{"assign": "/args/assignee_actor_id", "setCustomFieldValue": "/args/value"}

func checkPlaceholders(name, at string, raw json.RawMessage) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil
	}
	switch raw[0] {
	case '{':
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			return &ShapeError{at}
		}
		for _, k := range slices.Sorted(maps.Keys(m)) {
			if err := checkPlaceholders(name, at+"/"+escapePointer(k), m[k]); err != nil {
				return err
			}
		}
	case '[':
		var l []json.RawMessage
		if err := json.Unmarshal(raw, &l); err != nil {
			return &ShapeError{at}
		}
		for i, v := range l {
			if err := checkPlaceholders(name, at+"/"+strconv.Itoa(i), v); err != nil {
				return err
			}
		}
	case '"':
		s, _ := stringValue(raw)
		switch {
		case s == Item && at != "/args/item_id":
			return &ShapeError{at}
		case s == Actor && actorAllowed[name] != at:
			return &ShapeError{at}
		}
	}
	return nil
}

// Substitute returns an action's args for one run: "@item" and "@actor"
// replaced by the item's and the triggering actor's ids, and for
// addComment the derived comment_id added. The action must have passed
// CheckShape.
func Substitute(a Action, itemID, actorID, commentID string) (json.RawMessage, error) {
	var args map[string]json.RawMessage
	if err := json.Unmarshal(a.Args, &args); err != nil {
		return nil, err
	}
	item, _ := json.Marshal(itemID)
	args["item_id"] = item
	if at, ok := actorAllowed[a.Name]; ok {
		key := strings.TrimPrefix(at, "/args/")
		if s, ok := stringValue(args[key]); ok && s == Actor {
			args[key], _ = json.Marshal(actorID)
		}
	}
	if a.Name == "addComment" {
		args["comment_id"], _ = json.Marshal(commentID)
	}
	return json.Marshal(args)
}

// The purposes of derived ids, so that the ids of one run never collide.
const (
	PurposeMutation = "mutation"
	PurposeComment  = "comment"
)

// DeriveID returns the id a run uses for an action: a UUIDv7 with the
// triggering event's timestamp and the rest from SHA-256 over the
// purpose, the event, the automation and the action's index. A retry of
// the same run derives the same ids, so the mutation executor answers it
// with the stored result instead of applying the action again. eventID
// must be a UUIDv7.
func DeriveID(purpose string, eventID, automationID uuid.UUID, index int) uuid.UUID {
	h := sha256.New()
	h.Write([]byte("meadowboard automation " + purpose + "\x00"))
	h.Write(eventID[:])
	h.Write(automationID[:])
	h.Write([]byte("\x00" + strconv.Itoa(index)))
	sum := h.Sum(nil)
	var id uuid.UUID
	copy(id[:6], eventID[:6]) // the 48-bit millisecond timestamp
	copy(id[6:], sum[:10])
	id[6] = 0x70 | id[6]&0x0f // version 7
	id[8] = 0x80 | id[8]&0x3f // RFC 9562 variant
	return id
}

func stringValue(raw json.RawMessage) (string, bool) {
	var s string
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

func escapePointer(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}
