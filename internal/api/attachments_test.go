package api

import (
	"testing"
)

const attachment1 = "0193a5e0-0000-7000-8000-00000000f601"

func TestAttachments_AddAndRemove(t *testing.T) {
	env := newItemsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:write", "items:write", "items:read", "attachments:write")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x"}))

	res := decodeResult(t, env.send(t, "addAttachment", map[string]any{
		"attachment_id": attachment1, "item_id": item1, "url": "https://files.example.com/a.pdf", "name": " Spec ", "mime_type": "application/pdf",
	}))
	got := env.item(t, item1).Attachments
	if len(got) != 1 || got[0].Name != "Spec" || got[0].CreatedByActorID != testHumanID || got[0].SourceAppActorID != nil {
		t.Fatalf("attachments = %+v", got)
	}
	ev := env.lastEvent(t, "attachment.added")
	if ev.Subject.Kind != "attachment" || ev.Subject.ProjectID != newProject || ev.Seq != res.Seq {
		t.Fatalf("attachment.added = %+v", ev)
	}

	tests := []struct {
		name   string
		args   map[string]any
		status int
		reason string
	}{
		{"same id", map[string]any{"attachment_id": attachment1, "item_id": item1, "url": "https://x.example/b", "name": "b"}, 400, "mutation.id_conflict"},
		{"http url", map[string]any{"attachment_id": "0193a5e0-0000-7000-8000-00000000f602", "item_id": item1, "url": "http://x.example/b", "name": "b"}, 400, "mutation.args_invalid"},
		{"url with user info", map[string]any{"attachment_id": "0193a5e0-0000-7000-8000-00000000f603", "item_id": item1, "url": "https://" + "user-info" + "@x.example/b", "name": "b"}, 400, "mutation.args_invalid"},
		{"blank name", map[string]any{"attachment_id": "0193a5e0-0000-7000-8000-00000000f604", "item_id": item1, "url": "https://x.example/b", "name": "  "}, 400, "mutation.args_invalid"},
		{"unknown item", map[string]any{"attachment_id": "0193a5e0-0000-7000-8000-00000000f605", "item_id": item2, "url": "https://x.example/b", "name": "b"}, 404, "item.not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.send(t, "addAttachment", tt.args), tt.status, tt.reason)
		})
	}

	removed := decodeResult(t, env.send(t, "removeAttachment", map[string]any{"attachment_id": attachment1}))
	if got := env.item(t, item1).Attachments; len(got) != 0 {
		t.Fatalf("attachments = %+v", got)
	}
	env.lastEvent(t, "attachment.removed")
	if again := decodeResult(t, env.send(t, "removeAttachment", map[string]any{"attachment_id": attachment1})); again.Seq != removed.Seq {
		t.Fatalf("second remove = %+v", again)
	}
	assertProblem(t, env.send(t, "removeAttachment", map[string]any{"attachment_id": "0193a5e0-0000-7000-8000-00000000f6ff"}), 404, "attachment.not_found")
}

func TestAttachments_HiddenItemIsNotFound(t *testing.T) {
	env := newItemsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:write", "items:write", "items:read", "attachments:write", "confidential:read")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "secret", "confidential": true}))
	decodeResult(t, env.send(t, "addAttachment", map[string]any{"attachment_id": attachment1, "item_id": item1, "url": "https://x.example/a", "name": "a"}))

	env.token = env.issue(t, testHumanID, "", "attachments:write")
	assertProblem(t, env.send(t, "removeAttachment", map[string]any{"attachment_id": attachment1}), 404, "attachment.not_found")
	assertProblem(t, env.send(t, "addAttachment", map[string]any{"attachment_id": "0193a5e0-0000-7000-8000-00000000f602", "item_id": item1, "url": "https://x.example/b", "name": "b"}), 404, "item.not_found")
}
