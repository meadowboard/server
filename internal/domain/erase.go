package domain

import (
	"encoding/json"
	"fmt"
)

// ErasePayload returns an event payload without the text people, agents
// and apps wrote in it (specs/erasure.md): strings become empty and
// optional ones null, while ids, dates, numbers and the names of changed
// fields stay. It covers the events of items and of everything erased with
// them, and those of documents and project updates; other payloads are
// returned unchanged.
func ErasePayload(eventType string, payload json.RawMessage) (json.RawMessage, error) {
	return eraseWith(payloadErasers, eventType, payload)
}

// ErasePersonPayload returns an event payload without a person's name and
// email address, and without the text of their personal views. The caller
// chooses the events that are about the person.
func ErasePersonPayload(eventType string, payload json.RawMessage) (json.RawMessage, error) {
	return eraseWith(personErasers, eventType, payload)
}

func eraseWith(erasers map[string]func(p map[string]any) error, eventType string, payload json.RawMessage) (json.RawMessage, error) {
	erase, ok := erasers[eventType]
	if !ok {
		return payload, nil
	}
	var p map[string]any
	if err := json.Unmarshal(payload, &p); err != nil {
		return nil, fmt.Errorf("domain: erase %s payload: %w", eventType, err)
	}
	if err := erase(p); err != nil {
		return nil, err
	}
	return json.Marshal(p)
}

var payloadErasers = map[string]func(p map[string]any) error{
	"item.created": func(p map[string]any) error {
		it := object(p, "item")
		blank(it, "title", "body_md")
		if _, ok := it["custom_fields"]; ok {
			it["custom_fields"] = map[string]any{}
		}
		criteria, _ := it["criteria"].([]any)
		for _, c := range criteria {
			if c, ok := c.(map[string]any); ok {
				blank(c, "text")
			}
		}
		return nil
	},
	"item.updated": func(p map[string]any) error {
		changes := object(p, "changes")
		for _, field := range []string{"title", "body_md"} {
			blank(object(changes, field), "from", "to")
		}
		for _, fields := range object(changes, "custom_fields") {
			fields, _ := fields.(map[string]any)
			for key := range fields {
				clearFields(object(fields, key), "from", "to")
			}
		}
		criteria := object(changes, "criteria")
		for id := range criteria {
			change := object(criteria, id)
			blank(object(change, "from"), "text")
			blank(object(change, "to"), "text")
		}
		return nil
	},
	"comment.created": func(p map[string]any) error {
		blank(object(p, "comment"), "body_md")
		return nil
	},
	"comment.edited": func(p map[string]any) error {
		blank(object(object(p, "changes"), "body_md"), "from", "to")
		return nil
	},
	"attachment.added": func(p map[string]any) error {
		a := object(p, "attachment")
		blank(a, "name", "url")
		clearFields(a, "mime_type", "preview_url")
		return nil
	},
	"worklog.logged": func(p map[string]any) error {
		blank(object(p, "worklog"), "note")
		return nil
	},
	"proposal.created": func(p map[string]any) error {
		pr := object(p, "proposal")
		if m := object(pr, "mutation"); m != nil {
			m["args"] = map[string]any{}
		}
		clearFields(pr, "rationale_md")
		delete(pr, "evidence")
		return nil
	},
	"proposal.approved": func(p map[string]any) error {
		clearFields(p, "note_md")
		if _, ok := p["edited_args"]; ok {
			p["edited_args"] = map[string]any{}
		}
		return nil
	},
	"proposal.rejected": func(p map[string]any) error {
		clearFields(p, "reason_md")
		return nil
	},
	"proposal.conflict": func(p map[string]any) error {
		p["current"] = map[string]any{}
		return nil
	},
	"document.created": func(p map[string]any) error {
		blank(object(p, "document"), "title", "body_md")
		return nil
	},
	"document.updated": func(p map[string]any) error {
		changes := object(p, "changes")
		for _, field := range []string{"title", "body_md"} {
			blank(object(changes, field), "from", "to")
		}
		return nil
	},
	"project_update.posted": func(p map[string]any) error {
		blank(object(p, "update"), "body_md")
		return nil
	},
}

var personErasers = map[string]func(p map[string]any) error{
	"actor.created": func(p map[string]any) error {
		blank(object(p, "actor"), "display_name")
		return nil
	},
	"invitation.created": func(p map[string]any) error {
		blank(p, "email")
		return nil
	},
	"view.created": func(p map[string]any) error {
		v := object(p, "view")
		blank(v, "name", "description")
		if _, ok := v["filter"]; ok {
			v["filter"] = map[string]any{"all": []any{}}
		}
		return nil
	},
	"view.updated": func(p map[string]any) error {
		changes := object(p, "changes")
		for _, field := range []string{"name", "description"} {
			blank(object(changes, field), "from", "to")
		}
		if f := object(changes, "filter"); f != nil {
			f["from"], f["to"] = map[string]any{"all": []any{}}, map[string]any{"all": []any{}}
		}
		return nil
	},
}

// notification.created embeds the event it is about, so its eraser calls
// ErasePayload again and can't be part of the map's initialiser.
func init() {
	payloadErasers["notification.created"] = func(p map[string]any) error {
		e := object(object(p, "notification"), "event")
		eventType, _ := e["type"].(string)
		inner, err := json.Marshal(e["payload"])
		if err != nil || eventType == "" {
			return err
		}
		erased, err := ErasePayload(eventType, inner)
		if err != nil {
			return err
		}
		e["payload"] = erased
		return nil
	}
}

// object returns the object at key, or nil. Reading from and blanking a
// nil object do nothing.
func object(m map[string]any, key string) map[string]any {
	o, _ := m[key].(map[string]any)
	return o
}

// blank empties the keys the object has.
func blank(m map[string]any, keys ...string) {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			m[k] = ""
		}
	}
}

// clearFields sets the keys the object has to null.
func clearFields(m map[string]any, keys ...string) {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			m[k] = nil
		}
	}
}
