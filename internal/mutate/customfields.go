package mutate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
)

type setCustomFieldValueArgs struct {
	ItemID string          `json:"item_id"`
	App    string          `json:"app"`
	Key    string          `json:"key"`
	Value  json.RawMessage `json:"value"`
}

type customFieldsPayload struct {
	Changes map[string]map[string]map[string]fieldChange `json:"changes"`
	Version int64                                        `json:"version"`
}

// setCustomFieldValue implements specs/mutations/setCustomFieldValue.md.
func setCustomFieldValue(ctx context.Context, m *Mutation) error {
	var a setCustomFieldValueArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	var value json.RawMessage // nil clears the value
	if !bytes.Equal(bytes.TrimSpace(a.Value), []byte("null")) {
		value = a.Value
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	if m.Caller.Actor.Kind == "app" {
		own, err := m.DB.GetApp(ctx, m.Caller.Actor.ID)
		if err != nil {
			return err
		}
		if own.AppKey != a.App {
			return m.Reject("custom_field.namespace_not_allowed")
		}
	}
	check := checkField
	if a.App == domain.WorkspaceNamespace {
		check = func(ctx context.Context, m *Mutation, _, key string, value json.RawMessage) error {
			return checkWorkspaceField(ctx, m, it.ProjectID, key, value)
		}
	}
	if err := check(ctx, m, a.App, a.Key, value); err != nil {
		return err
	}

	current := any(nil)
	if v, ok := it.CustomFields[a.App][a.Key]; ok {
		current = v
	}
	if base := m.Request.Base; base != nil && base.ItemVersion != nil && *base.ItemVersion < it.Version {
		changed, err := m.Tx.CustomFieldChangedSince(ctx, it.ID, *base.ItemVersion, a.App, a.Key, author(m))
		if err != nil {
			return err
		}
		if changed {
			return &Conflict{SubjectID: it.ID, Current: map[string]any{"custom_fields": map[string]map[string]any{a.App: {a.Key: current}}, "version": it.Version}}
		}
	}
	var next any
	if value != nil {
		if err := json.Unmarshal(value, &next); err != nil {
			return err
		}
	}
	if same, err := jsonEqual(current, next); err != nil || same {
		return err
	}
	if err := m.Tx.SetCustomFieldValue(ctx, it.ID, a.App, a.Key, value, m.Now); err != nil {
		return err
	}
	version, err := m.Tx.UpdateItem(ctx, it.ID, store.ItemChanges{}, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "item.updated", itemSubject(it), customFieldsPayload{
		Changes: map[string]map[string]map[string]fieldChange{"custom_fields": {a.App: {a.Key: {From: current, To: next}}}},
		Version: version,
	})
}

// checkField checks that the field exists and value fits it. Clearing is
// allowed for fields the app no longer declares, but not after the app
// was uninstalled.
func checkField(ctx context.Context, m *Mutation, app, key string, value json.RawMessage) error {
	installed, err := m.DB.GetAppByKey(ctx, app)
	if errors.Is(err, store.ErrNotFound) {
		used, err := m.Tx.CustomFieldNamespaceUsed(ctx, app)
		if err != nil {
			return err
		}
		switch {
		case used:
			return m.Reject("custom_field.read_only")
		case value != nil:
			return m.Reject("custom_field.not_found")
		}
		return nil // clearing a value that was never set
	}
	if err != nil {
		return err
	}
	fields, err := domain.ManifestCustomFields(installed.Manifest)
	if err != nil {
		return err
	}
	for _, f := range fields {
		if f.Key != key {
			continue
		}
		if value != nil && !f.ValidCustomFieldValue(value) {
			return m.Reject("custom_field.value_invalid")
		}
		return nil
	}
	if value != nil {
		return m.Reject("custom_field.not_found")
	}
	return nil
}

// checkWorkspaceField checks that a field defined in the workspace applies
// to items of the project and that value fits it (specs/fields.md,
// Values). Archived fields are read-only. A value whose field no longer
// applies, for example after the item moved, can only be cleared.
func checkWorkspaceField(ctx context.Context, m *Mutation, projectID, key string, value json.RawMessage) error {
	f, err := m.Tx.FieldForProject(ctx, projectID, key)
	if errors.Is(err, store.ErrNotFound) {
		if value != nil {
			return m.Reject("custom_field.not_found")
		}
		return nil
	} else if err != nil {
		return err
	}
	if f.ArchivedAt != nil {
		return m.Reject("custom_field.read_only")
	}
	if value == nil {
		return nil
	}
	ids := make([]string, len(f.Options))
	for i, o := range f.Options {
		ids[i] = o.ID
	}
	if !domain.ValidFieldValue(f.Type, ids, value) {
		return m.Reject("custom_field.value_invalid")
	}
	if f.Type == "actor" {
		var id string
		_ = json.Unmarshal(value, &id)
		if _, err := m.DB.GetActor(ctx, id); errors.Is(err, store.ErrNotFound) {
			return m.Reject("custom_field.value_invalid")
		} else if err != nil {
			return err
		}
	}
	return nil
}

func jsonEqual(a, b any) (bool, error) {
	ja, err := json.Marshal(a)
	if err != nil {
		return false, err
	}
	jb, err := json.Marshal(b)
	if err != nil {
		return false, err
	}
	return bytes.Equal(ja, jb), nil
}
