package mutate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/domain/filter"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

var (
	viewLayouts     = []string{"list", "board", "table", "timeline", "calendar"}
	viewGroupFields = []string{"status", "status_category", "priority", "assignee", "label", "cycle", "release", "project", "team", "parent"}
	viewProperties  = []string{"key", "status", "priority", "assignee", "labels", "cycle", "release", "start_on", "due_on", "estimate", "project", "parent", "created_at", "updated_at", "status_changed_at"}
	// defaultViewProperties are the properties of a view created without any.
	defaultViewProperties = []string{"key", "status", "priority", "assignee"}
)

type viewOrderArgs struct {
	Field     string `json:"field"`
	Direction string `json:"direction"`
}

// viewSettings are the fields of a view that createView sets and
// updateView changes.
type viewSettings struct {
	Name        *string         `json:"name"`
	Description *string         `json:"description"`
	Shared      *bool           `json:"shared"`
	Layout      *string         `json:"layout"`
	Filter      json.RawMessage `json:"filter"`
	GroupBy     json.RawMessage `json:"group_by"`
	SubGroupBy  json.RawMessage `json:"sub_group_by"`
	OrderBy     *viewOrderArgs  `json:"order_by"`
	Properties  []string        `json:"properties"`
}

type createViewArgs struct {
	ViewID string `json:"view_id"`
	Scope  struct {
		Kind string  `json:"kind"`
		ID   *string `json:"id"`
	} `json:"scope"`
	viewSettings
}

// apply validates the settings in s and writes them to w. pointer is the
// JSON pointer of the settings object in the args.
func (s viewSettings) apply(w *store.View, pointer string) error {
	if s.Name != nil {
		name := domain.NormalizeText(*s.Name)
		if !domain.TextLengthBetween(name, 1, 100) {
			return InvalidArg(pointer + "/name")
		}
		w.Name = name
	}
	if s.Description != nil {
		d := domain.NormalizeText(*s.Description)
		if !domain.TextLengthBetween(d, 0, 500) {
			return InvalidArg(pointer + "/description")
		}
		w.Description = d
	}
	if s.Shared != nil {
		w.Shared = *s.Shared
	}
	if s.Layout != nil {
		if !slices.Contains(viewLayouts, *s.Layout) {
			return InvalidArg(pointer + "/layout")
		}
		w.Layout = *s.Layout
	}
	if s.Filter != nil {
		// Relative values are kept as they are; any moment checks them.
		_, err := filter.Parse(s.Filter, filter.Moment{Today: time.Unix(0, 0).UTC(), Now: time.Unix(0, 0).UTC(), Me: "00000000-0000-0000-0000-000000000000"})
		var invalid *filter.Error
		if errors.As(err, &invalid) {
			return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "filter.invalid", Detail: pointer + "/filter" + invalid.Pointer}
		} else if err != nil {
			return err
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, s.Filter); err != nil {
			return InvalidArg(pointer + "/filter")
		}
		w.Filter = compact.Bytes()
	}
	for _, g := range []struct {
		raw  json.RawMessage
		dst  *string
		name string
	}{{s.GroupBy, &w.GroupBy, "/group_by"}, {s.SubGroupBy, &w.SubGroupBy, "/sub_group_by"}} {
		if g.raw == nil {
			continue
		}
		var v *string
		if err := json.Unmarshal(g.raw, &v); err != nil || (v != nil && !slices.Contains(viewGroupFields, *v) && !isCustomFieldName(*v)) {
			return InvalidArg(pointer + g.name)
		}
		*g.dst = deref(v)
	}
	if w.SubGroupBy != "" && (w.GroupBy == "" || w.SubGroupBy == w.GroupBy) {
		return InvalidArg(pointer + "/sub_group_by")
	}
	if s.OrderBy != nil {
		o, ok := filter.ParseOrder(s.OrderBy.Field, s.OrderBy.Direction)
		if !ok || s.OrderBy.Field == "" {
			return InvalidArg(pointer + "/order_by")
		}
		w.OrderField, w.OrderDesc = o.Field, o.Desc
	}
	if s.Properties != nil {
		if len(s.Properties) > 20 {
			return InvalidArg(pointer + "/properties")
		}
		for i, p := range s.Properties {
			if (!slices.Contains(viewProperties, p) && !isCustomFieldName(p)) || slices.Contains(s.Properties[:i], p) {
				return InvalidArg(pointer + "/properties")
			}
		}
		w.Properties = slices.Clone(s.Properties)
	}
	return nil
}

// isCustomFieldName reports whether name is field:<key>, a custom field
// defined in the workspace (specs/fields.md).
func isCustomFieldName(name string) bool {
	key, ok := strings.CutPrefix(name, filter.CustomPrefix)
	return ok && domain.ValidFieldKey(key)
}

func viewSubject(w store.View) store.Subject {
	s := store.Subject{Kind: "view", ID: w.ID}
	if w.ScopeKind == "project" {
		s.ProjectID = w.ScopeID
	}
	return s
}

// emitView emits a view event: to the owner alone for a personal view,
// and as a shared view's event when the view is or was shared.
func emitView(ctx context.Context, m *Mutation, event string, w store.View, wasShared bool, payload any) error {
	if !w.Shared && !wasShared {
		return m.EmitToPerson(ctx, event, viewSubject(w), w.OwnerActorID, payload)
	}
	return m.Emit(ctx, event, viewSubject(w), payload)
}

// viewOwner is who owns the views the caller creates: its principal.
func viewOwner(m *Mutation) string {
	if p := m.Caller.Viewer.PrincipalID; p != "" {
		return p
	}
	return m.Caller.Actor.ID
}

// createView implements specs/mutations/createView.md.
func createView(ctx context.Context, m *Mutation) error {
	var a createViewArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	w := store.View{ID: a.ViewID, ScopeKind: a.Scope.Kind, OwnerActorID: viewOwner(m), Layout: "list", Filter: json.RawMessage(`{"all":[]}`),
		OrderField: "rank", Properties: slices.Clone(defaultViewProperties), CreatedAt: m.Now, UpdatedAt: m.Now, Version: 1}
	if a.Name == nil {
		return InvalidArg("/name")
	}
	if err := a.apply(&w, ""); err != nil {
		return err
	}
	if w.Shared && m.Caller.Viewer.Role == "guest" {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	id := deref(a.Scope.ID)
	switch a.Scope.Kind {
	case "workspace":
		if id != "" {
			return InvalidArg("/scope/id")
		}
	case "team":
		if _, err := m.Tx.LockTeam(ctx, m.Caller.Viewer, id); errors.Is(err, store.ErrNotFound) {
			return m.Reject("team.not_found")
		} else if err != nil {
			return err
		}
	case "project":
		// In the transaction, so a change set can create a view in a project
		// an earlier step created.
		if _, err := m.Tx.LockProject(ctx, m.Caller.Viewer, id); errors.Is(err, store.ErrNotFound) {
			return m.Reject("project.not_found")
		} else if err != nil {
			return err
		}
	default:
		return InvalidArg("/scope/kind")
	}
	w.ScopeID = id
	if taken, err := m.Tx.EntityIDTaken(ctx, "views", w.ID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/view_id"}
	}
	if err := m.Tx.InsertView(ctx, w); err != nil {
		return err
	}
	return emitView(ctx, m, "view.created", w, w.Shared, struct {
		View wire.View `json:"view"`
	}{wire.FromView(w)})
}

// lockChangeableView locks a view the caller may change: its own personal
// views, and shared views it can see unless it is a guest.
func lockChangeableView(ctx context.Context, m *Mutation, id string) (store.View, error) {
	w, err := m.Tx.LockView(ctx, m.Caller.Viewer, id)
	if errors.Is(err, store.ErrNotFound) {
		return w, NotFound("view")
	} else if err != nil {
		return w, err
	}
	if w.Shared && m.Caller.Viewer.Role == "guest" {
		return w, Reject(http.StatusForbidden, "permission.denied")
	}
	return w, nil
}

type updateViewArgs struct {
	ViewID string       `json:"view_id"`
	Fields viewSettings `json:"fields"`
}

// updateView implements specs/mutations/updateView.md.
func updateView(ctx context.Context, m *Mutation) error {
	var a updateViewArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	w, err := lockChangeableView(ctx, m, a.ViewID)
	if err != nil {
		return err
	}
	next := w
	next.Properties = slices.Clone(w.Properties)
	if err := a.Fields.apply(&next, "/fields"); err != nil {
		return err
	}
	if next.Shared && m.Caller.Viewer.Role == "guest" {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	changes := map[string]fieldChange{}
	if next.Name != w.Name {
		changes["name"] = fieldChange{From: w.Name, To: next.Name}
	}
	if next.Description != w.Description {
		changes["description"] = fieldChange{From: w.Description, To: next.Description}
	}
	if next.Shared != w.Shared {
		changes["shared"] = fieldChange{From: w.Shared, To: next.Shared}
	}
	if next.Layout != w.Layout {
		changes["layout"] = fieldChange{From: w.Layout, To: next.Layout}
	}
	if !bytes.Equal(next.Filter, w.Filter) {
		changes["filter"] = fieldChange{From: w.Filter, To: next.Filter}
	}
	if next.GroupBy != w.GroupBy {
		changes["group_by"] = fieldChange{From: wire.Nullable(w.GroupBy), To: wire.Nullable(next.GroupBy)}
	}
	if next.SubGroupBy != w.SubGroupBy {
		changes["sub_group_by"] = fieldChange{From: wire.Nullable(w.SubGroupBy), To: wire.Nullable(next.SubGroupBy)}
	}
	if next.OrderField != w.OrderField || next.OrderDesc != w.OrderDesc {
		changes["order_by"] = fieldChange{From: wire.Order(w.OrderField, w.OrderDesc), To: wire.Order(next.OrderField, next.OrderDesc)}
	}
	if !slices.Equal(next.Properties, w.Properties) {
		changes["properties"] = fieldChange{From: nonNil(w.Properties), To: next.Properties}
	}
	if len(changes) == 0 {
		return nil
	}
	version, err := m.Tx.UpdateView(ctx, next, m.Now)
	if err != nil {
		return err
	}
	return emitView(ctx, m, "view.updated", next, w.Shared, versionedChanges{Changes: changes, Version: version})
}

type viewArgs struct {
	ViewID string `json:"view_id"`
}

// deleteView implements specs/mutations/deleteView.md.
func deleteView(ctx context.Context, m *Mutation) error {
	var a viewArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	w, err := lockChangeableView(ctx, m, a.ViewID)
	if err != nil {
		return err
	}
	if err := m.Tx.DeleteView(ctx, w.ID); err != nil {
		return err
	}
	return emitView(ctx, m, "view.deleted", w, w.Shared, struct{}{})
}
