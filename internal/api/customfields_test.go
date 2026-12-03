package api

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

const (
	filesApp      = "com.example.files"
	filesAppActor = "0193a5e0-0000-7000-8000-00000000a010"
	otherAppActor = "0193a5e0-0000-7000-8000-00000000a011"
)

// withApps installs two apps; the files app declares three fields.
func (e *itemsEnv) withApps(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	err := e.db.InTx(ctx, func(tx *store.Tx) error {
		for _, a := range []struct{ id, key, manifest string }{
			{filesAppActor, filesApp, `{"id": "com.example.files", "custom_fields": [
				{"key": "path", "type": "string", "label_key": "f.path"},
				{"key": "size", "type": "number", "label_key": "f.size"},
				{"key": "tier", "type": "enum", "label_key": "f.tier", "options": [{"value": "gold", "label_key": "f.gold"}]}
			]}`},
			{otherAppActor, "com.example.other", `{"id": "com.example.other"}`},
		} {
			if err := tx.InsertActor(ctx, store.Actor{ID: a.id, Kind: "app", DisplayName: a.key, Status: "active"}, e.clock.Now()); err != nil {
				return err
			}
			if err := tx.InsertApp(ctx, store.InstalledApp{ActorID: a.id, AppKey: a.key, Manifest: json.RawMessage(a.manifest)}, testHumanID, []string{"items:write"}, e.clock.Now()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func setField(key string, value any) map[string]any {
	return map[string]any{"item_id": item1, "app": filesApp, "key": key, "value": value}
}

func TestSetCustomFieldValue_SetsChangesAndClears(t *testing.T) {
	env := newItemsEnv(t)
	env.withApps(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x"}))

	decodeResult(t, env.send(t, "setCustomFieldValue", setField("path", "/docs/a.pdf")))
	decodeResult(t, env.send(t, "setCustomFieldValue", setField("size", 1024)))
	it := env.item(t, item1).Item
	if it.CustomFields[filesApp]["path"] != "/docs/a.pdf" || it.CustomFields[filesApp]["size"] != float64(1024) || it.Version != 3 {
		t.Fatalf("item = %+v", it)
	}
	ev := env.lastEvent(t, "item.updated")
	var p struct {
		Changes struct {
			CustomFields map[string]map[string]struct{ From, To any } `json:"custom_fields"`
		} `json:"changes"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	if c := p.Changes.CustomFields[filesApp]["size"]; c.From != nil || c.To != float64(1024) {
		t.Fatalf("payload = %s", ev.Payload)
	}

	// The same value again is a no-op.
	res := decodeResult(t, env.send(t, "setCustomFieldValue", setField("size", 1024)))
	if res.Seq != ev.Seq {
		t.Fatalf("no-op = %+v", res)
	}
	decodeResult(t, env.send(t, "setCustomFieldValue", setField("path", nil)))
	if _, ok := env.item(t, item1).Item.CustomFields[filesApp]["path"]; ok {
		t.Fatal("cleared value is still there")
	}

	// Another field changed after version 3 doesn't conflict; the same one does.
	if r := decodeResult(t, env.send(t, "setCustomFieldValue", setField("tier", "gold"), 3)); r.Status != "applied" {
		t.Fatalf("other field = %+v", r)
	}
	decodeResult(t, env.sendAs(t, env.colleague(t), "setCustomFieldValue", setField("size", 2048)))
	if r := decodeResult(t, env.send(t, "setCustomFieldValue", setField("size", 7), 2)); r.Status != "conflict" {
		t.Fatalf("same field = %+v", r)
	}
}

func TestSetCustomFieldValue_Rejections(t *testing.T) {
	env := newItemsEnv(t)
	env.withApps(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x"}))
	other := env.issue(t, otherAppActor, "", "items:write")
	own := env.issue(t, filesAppActor, "", "items:write")

	tests := []struct {
		name   string
		token  string
		args   map[string]any
		status int
		reason string
	}{
		{"unknown key", "", setField("color", "red"), 404, "custom_field.not_found"},
		{"unknown app", "", map[string]any{"item_id": item1, "app": "com.example.none", "key": "x", "value": 1}, 404, "custom_field.not_found"},
		{"wrong type", "", setField("size", "big"), 422, "custom_field.value_invalid"},
		{"not an option", "", setField("tier", "bronze"), 422, "custom_field.value_invalid"},
		{"another app's field", other, setField("path", "/x"), 403, "custom_field.namespace_not_allowed"},
		{"unknown item", "", map[string]any{"item_id": item2, "app": filesApp, "key": "path", "value": "/x"}, 404, "item.not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			token := tt.token
			if token == "" {
				token = env.token
			}
			env.n++
			rec := env.mutate(t, token, map[string]any{"client_mutation_id": mutationID(env.n), "name": "setCustomFieldValue", "version": 1, "args": tt.args})
			assertProblem(t, rec, tt.status, tt.reason)
		})
	}

	// An app may set its own fields, and is recorded as the actor.
	env.n++
	decodeResult(t, env.mutate(t, own, map[string]any{"client_mutation_id": mutationID(env.n), "name": "setCustomFieldValue", "version": 1, "args": setField("path", "/own")}))
	if ev := env.lastEvent(t, "item.updated"); ev.ActorID != filesAppActor {
		t.Fatalf("actor = %s", ev.ActorID)
	}
	// Clearing a field that was never set needs no declaration.
	decodeResult(t, env.send(t, "setCustomFieldValue", setField("gone", nil)))
}

func TestSetCustomFieldValue_UninstalledAppIsReadOnly(t *testing.T) {
	env := newItemsEnv(t)
	env.withApps(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x"}))
	decodeResult(t, env.send(t, "setCustomFieldValue", setField("path", "/kept")))
	ctx := context.Background()
	if err := env.db.InTx(ctx, func(tx *store.Tx) error { return tx.UninstallApp(ctx, filesAppActor, env.clock.Now()) }); err != nil {
		t.Fatal(err)
	}

	if got := env.item(t, item1).Item.CustomFields[filesApp]["path"]; got != "/kept" {
		t.Fatalf("value after uninstall = %v", got)
	}
	assertProblem(t, env.send(t, "setCustomFieldValue", setField("path", "/new")), 422, "custom_field.read_only")
	assertProblem(t, env.send(t, "setCustomFieldValue", setField("path", nil)), 422, "custom_field.read_only")
}
