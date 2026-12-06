package mutate

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

func fieldSubject(f store.Field) store.Subject {
	s := store.Subject{Kind: "field", ID: f.ID}
	if f.ProjectID != nil {
		s.ProjectID = *f.ProjectID
	}
	return s
}

// mayManageFields checks that the caller may manage the fields of a
// scope: owners and admins the workspace-wide fields, project managers
// those of their open projects.
func mayManageFields(ctx context.Context, m *Mutation, projectID *string) error {
	if projectID == nil {
		if role := m.Caller.Viewer.Role; role != "owner" && role != "admin" {
			return Reject(http.StatusForbidden, "permission.denied")
		}
		return nil
	}
	_, err := lockOpenManagedProject(ctx, m, *projectID)
	return err
}

// checkFieldOptions validates the options of a field of fieldType, at
// pointer in the args.
func checkFieldOptions(fieldType string, options []store.FieldOption, pointer string) error {
	if !domain.FieldTypeHasOptions(fieldType) {
		if len(options) > 0 {
			return InvalidArg(pointer)
		}
		return nil
	}
	if len(options) == 0 {
		return InvalidArg(pointer)
	}
	ids, names := make([]string, len(options)), make([]string, len(options))
	for i, o := range options {
		ids[i], names[i] = o.ID, o.Name
	}
	if i := domain.InvalidFieldOption(ids, names); i >= 0 {
		return InvalidArg(pointer + "/" + strconv.Itoa(i))
	}
	for i := range options {
		options[i].Name = domain.NormalizeText(options[i].Name)
	}
	return nil
}

type createFieldArgs struct {
	FieldID   string              `json:"field_id"`
	ProjectID *string             `json:"project_id"`
	Key       string              `json:"key"`
	Name      string              `json:"name"`
	Type      string              `json:"type"`
	Options   []store.FieldOption `json:"options"`
}

// createField implements specs/mutations/createField.md.
func createField(ctx context.Context, m *Mutation) error {
	var a createFieldArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	name := domain.NormalizeText(a.Name)
	if !domain.TextLengthBetween(name, 1, 50) {
		return InvalidArg("/name")
	}
	if !domain.ValidFieldKey(a.Key) {
		return InvalidArg("/key")
	}
	if err := checkFieldOptions(a.Type, a.Options, "/options"); err != nil {
		return err
	}
	if err := mayManageFields(ctx, m, a.ProjectID); err != nil {
		return err
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "fields", a.FieldID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/field_id"}
	}
	if taken, err := m.Tx.FieldKeyTaken(ctx, a.ProjectID, a.Key); err != nil {
		return err
	} else if taken {
		return m.Reject("field.key_taken")
	}
	if n, err := m.Tx.CountFields(ctx, a.ProjectID); err != nil {
		return err
	} else if n >= domain.MaxFieldsPerScope {
		return m.Reject("field.limit_reached")
	}
	options := a.Options
	if options == nil {
		options = []store.FieldOption{}
	}
	f, err := m.Tx.InsertField(ctx, store.Field{ID: a.FieldID, ProjectID: a.ProjectID, Key: a.Key, Name: name, Type: a.Type, Options: options}, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "field.created", fieldSubject(f), struct {
		Field wire.Field `json:"field"`
	}{wire.FromField(f)})
}

// lockManagedField locks a field the caller may manage.
func lockManagedField(ctx context.Context, m *Mutation, id string) (store.Field, error) {
	f, err := m.Tx.LockField(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return f, NotFound("field")
	} else if err != nil {
		return f, err
	}
	err = mayManageFields(ctx, m, f.ProjectID)
	var r *Rejection
	if errors.As(err, &r) && r.ReasonKey == "project.not_found" {
		return f, NotFound("field")
	}
	return f, err
}

type updateFieldArgs struct {
	FieldID string `json:"field_id"`
	Fields  struct {
		Name     *string              `json:"name"`
		Options  *[]store.FieldOption `json:"options"`
		Position *int                 `json:"position"`
	} `json:"fields"`
}

// updateField implements specs/mutations/updateField.md.
func updateField(ctx context.Context, m *Mutation) error {
	var a updateFieldArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	f, err := lockManagedField(ctx, m, a.FieldID)
	if err != nil {
		return err
	}
	changes := map[string]fieldChange{}
	next := f
	if n := a.Fields.Name; n != nil {
		v := domain.NormalizeText(*n)
		if !domain.TextLengthBetween(v, 1, 50) {
			return InvalidArg("/fields/name")
		}
		if v != f.Name {
			next.Name, changes["name"] = v, fieldChange{From: f.Name, To: v}
		}
	}
	if o := a.Fields.Options; o != nil {
		options := *o
		if options == nil {
			options = []store.FieldOption{}
		}
		if err := checkFieldOptions(f.Type, options, "/fields/options"); err != nil {
			return err
		}
		for _, old := range f.Options {
			if slices.ContainsFunc(options, func(o store.FieldOption) bool { return o.ID == old.ID }) {
				continue
			}
			if used, err := m.Tx.FieldOptionUsed(ctx, f.Key, old.ID); err != nil {
				return err
			} else if used {
				return m.Reject("field.option_in_use")
			}
		}
		if same, err := jsonEqual(options, f.Options); err != nil {
			return err
		} else if !same {
			next.Options, changes["options"] = options, fieldChange{From: f.Options, To: options}
		}
	}
	if p := a.Fields.Position; p != nil && *p != f.Position {
		next.Position, changes["position"] = *p, fieldChange{From: f.Position, To: *p}
	}
	if len(changes) == 0 {
		return nil
	}
	version, err := m.Tx.UpdateField(ctx, next, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "field.updated", fieldSubject(f), versionedChanges{Changes: changes, Version: version})
}

type fieldIDArgs struct {
	FieldID string `json:"field_id"`
}

// archiveField implements specs/mutations/archiveField.md.
func archiveField(ctx context.Context, m *Mutation) error { return setFieldArchived(ctx, m, true) }

// unarchiveField implements specs/mutations/unarchiveField.md.
func unarchiveField(ctx context.Context, m *Mutation) error { return setFieldArchived(ctx, m, false) }

func setFieldArchived(ctx context.Context, m *Mutation, archived bool) error {
	var a fieldIDArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	f, err := lockManagedField(ctx, m, a.FieldID)
	if err != nil {
		return err
	}
	if (f.ArchivedAt != nil) == archived {
		return nil // already so
	}
	event := "field.unarchived"
	f.ArchivedAt = nil
	if archived {
		now := m.Now
		event, f.ArchivedAt = "field.archived", &now
	}
	version, err := m.Tx.UpdateField(ctx, f, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, event, fieldSubject(f), struct {
		Version int64 `json:"version"`
	}{version})
}

type reorderFieldsArgs struct {
	ProjectID *string  `json:"project_id"`
	FieldIDs  []string `json:"field_ids"`
}

// reorderFields implements specs/mutations/reorderFields.md.
func reorderFields(ctx context.Context, m *Mutation) error {
	var a reorderFieldsArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if len(a.FieldIDs) == 0 || len(a.FieldIDs) > domain.MaxFieldsPerScope {
		return InvalidArg("/field_ids")
	}
	seen := make(map[string]bool, len(a.FieldIDs))
	for i, id := range a.FieldIDs {
		if seen[id] {
			return InvalidArg("/field_ids/" + strconv.Itoa(i))
		}
		seen[id] = true
	}
	if err := mayManageFields(ctx, m, a.ProjectID); err != nil {
		return err
	}
	fields, err := m.Tx.LockScopeFields(ctx, a.ProjectID)
	if err != nil {
		return err
	}
	byID := make(map[string]store.Field, len(fields))
	for _, f := range fields {
		byID[f.ID] = f
	}
	order := make([]store.Field, 0, len(fields))
	for i, id := range a.FieldIDs {
		f, ok := byID[id]
		if !ok {
			return &Rejection{HTTPStatus: http.StatusNotFound, ReasonKey: "field.not_found", Detail: "/field_ids/" + strconv.Itoa(i)}
		}
		order = append(order, f)
	}
	for _, f := range fields {
		if !seen[f.ID] {
			order = append(order, f)
		}
	}
	for i, f := range order {
		if f.Position == i {
			continue
		}
		from := f.Position
		f.Position = i
		version, err := m.Tx.UpdateField(ctx, f, m.Now)
		if err != nil {
			return err
		}
		changes := map[string]fieldChange{"position": {From: from, To: i}}
		if err := m.Emit(ctx, "field.updated", fieldSubject(f), versionedChanges{Changes: changes, Version: version}); err != nil {
			return err
		}
	}
	return nil
}
