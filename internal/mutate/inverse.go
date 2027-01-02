package mutate

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// inverseOf returns the steps that undo a configuration step, worked out
// from the state before the step runs (specs/change-sets.md, Revert). It
// returns no steps when the step cannot be undone, for example a deleted
// built-in status that has no name of its own.
func (e *Executor) inverseOf(ctx context.Context, tx *store.Tx, author Caller, st changeSetStep, s *spec.Mutation) ([]changeSetStep, error) {
	var args map[string]any
	if err := json.Unmarshal(st.Args, &args); err != nil {
		return nil, err
	}
	kind := s.Config.Kind
	idKey := kind + "_id"
	id, _ := args[idKey].(string)
	title := camelKind(kind)
	step := func(name string, args map[string]any) changeSetStep {
		raw, _ := json.Marshal(args)
		return changeSetStep{Name: name, Version: 1, Args: raw}
	}
	if kind == "settings" {
		cur, err := tx.LockSettings(ctx)
		if err != nil {
			return nil, err
		}
		before, err := asMap(wire.FromSettings(cur))
		if err != nil {
			return nil, err
		}
		fields, _ := args["fields"].(map[string]any)
		restore := map[string]any{}
		for k := range fields {
			restore[k] = before[k]
		}
		return e.validInverse(st.Name, map[string]any{"fields": restore}, nil), nil
	}
	switch st.Name {
	case "archiveProject":
		return []changeSetStep{step("unarchiveProject", map[string]any{idKey: id})}, nil
	case "unarchiveProject":
		return []changeSetStep{step("archiveProject", map[string]any{idKey: id})}, nil
	case "shipRelease":
		return []changeSetStep{step("reopenRelease", map[string]any{idKey: id})}, nil
	case "reopenRelease":
		return []changeSetStep{step("shipRelease", map[string]any{idKey: id})}, nil
	case "createField":
		// Fields are archived, never deleted (specs/fields.md).
		return []changeSetStep{step("archiveField", map[string]any{idKey: id})}, nil
	case "reorderFields":
		// Put every field of the scope back where it was.
		var a reorderFieldsArgs
		if err := json.Unmarshal(st.Args, &a); err != nil {
			return nil, nil // the step will be rejected anyway
		}
		fields, err := tx.LockScopeFields(ctx, a.ProjectID)
		if err != nil {
			return nil, err
		}
		if len(fields) == 0 {
			return nil, nil // the step will be rejected anyway
		}
		ids := make([]string, len(fields))
		for i, f := range fields {
			ids[i] = f.ID
		}
		inv := map[string]any{"field_ids": ids}
		if a.ProjectID != nil {
			inv["project_id"] = *a.ProjectID
		}
		return []changeSetStep{step("reorderFields", inv)}, nil
	case "archiveField", "unarchiveField":
		f, err := tx.LockField(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil // the step will be rejected anyway
		} else if err != nil {
			return nil, err
		}
		archive := st.Name == "archiveField"
		if (f.ArchivedAt != nil) == archive {
			return []changeSetStep{}, nil // the step changes nothing
		}
		other := "archiveField"
		if archive {
			other = "unarchiveField"
		}
		return []changeSetStep{step(other, map[string]any{idKey: id})}, nil
	}
	switch s.Config.Op {
	case "member":
		other := strings.Replace(st.Name, "add", "remove", 1)
		if strings.HasPrefix(st.Name, "remove") {
			other = strings.Replace(st.Name, "remove", "add", 1)
		}
		return []changeSetStep{{Name: other, Version: 1, Args: st.Args}}, nil
	case "create":
		if kind == "project" {
			return []changeSetStep{step("archiveProject", map[string]any{idKey: id})}, nil
		}
		return []changeSetStep{step("delete"+title, map[string]any{idKey: id})}, nil
	}
	before, err := e.configEntity(ctx, tx, author, kind, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil // the step will be rejected anyway
	} else if err != nil {
		return nil, err
	}
	switch s.Config.Op {
	case "update":
		fields, _ := args["fields"].(map[string]any)
		restore := map[string]any{}
		for k := range fields {
			restore[k] = before[k]
		}
		inv := e.validInverse("update"+title, map[string]any{idKey: id, "fields": restore}, func(a map[string]any) {
			for k, v := range restore {
				if v == nil {
					restore[k] = "" // a text field that can't be null was empty
				}
			}
		})
		return inv, nil
	case "delete":
		create := "create" + title
		cs, ok := e.Catalog.Lookup(create)
		if !ok {
			return nil, nil
		}
		createArgs := map[string]any{idKey: id}
		for _, p := range cs.ArgNames() {
			if v, ok := before[p]; ok && v != nil && p != idKey {
				createArgs[p] = v
			}
		}
		out := e.validInverse(create, createArgs, nil)
		if out == nil {
			return nil, nil
		}
		switch kind {
		case "team":
			members, _ := before["member_actor_ids"].([]any)
			for _, m := range members {
				out = append(out, step("addTeamMember", map[string]any{"team_id": id, "actor_id": m}))
			}
		case "initiative":
			projects, _ := before["project_ids"].([]any)
			for _, pr := range projects {
				out = append(out, step("addInitiativeProject", map[string]any{"initiative_id": id, "project_id": pr}))
			}
		case "release":
			if before["released_at"] != nil {
				out = append(out, step("shipRelease", map[string]any{"release_id": id}))
			}
		}
		return out, nil
	}
	return nil, nil
}

// validInverse returns a one-step inverse when its args match the
// mutation's schema. fix, when given, may adjust the args for one more
// try.
func (e *Executor) validInverse(name string, args map[string]any, fix func(map[string]any)) []changeSetStep {
	s, ok := e.Catalog.Lookup(name)
	if !ok {
		return nil
	}
	for try := 0; try < 2; try++ {
		raw, err := json.Marshal(args)
		if err != nil {
			return nil
		}
		if s.ValidateArgs(raw) == nil {
			return []changeSetStep{{Name: name, Version: 1, Args: raw}}
		}
		if fix == nil {
			return nil
		}
		fix(args)
		fix = nil
	}
	return nil
}

// configEntity reads a configured entity as its API representation, with
// after_status_id added for statuses so they can be put back in place.
func (e *Executor) configEntity(ctx context.Context, tx *store.Tx, author Caller, kind, id string) (map[string]any, error) {
	var v any
	switch kind {
	case "project":
		p, err := tx.LockProject(ctx, author.Viewer, id)
		if err != nil {
			return nil, err
		}
		v = wire.FromProject(p)
	case "status":
		projectID, ok, err := tx.StatusProject(ctx, id)
		if err != nil {
			return nil, err
		} else if !ok {
			return nil, store.ErrNotFound
		}
		statuses, err := tx.ProjectStatuses(ctx, projectID)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(statuses, func(s store.Status) bool { return s.ID == id })
		if i < 0 {
			return nil, store.ErrNotFound
		}
		out, err := asMap(wire.FromStatus(statuses[i]))
		if err != nil {
			return nil, err
		}
		out["after_status_id"] = nil
		if i > 0 {
			out["after_status_id"] = statuses[i-1].ID
		}
		return out, nil
	case "label":
		l, err := tx.LockLabel(ctx, id)
		if err != nil {
			return nil, err
		}
		v = wire.FromLabel(l)
	case "cycle":
		c, err := tx.LockCycle(ctx, id)
		if err != nil {
			return nil, err
		}
		v = wire.FromCycle(c)
	case "release":
		r, err := tx.LockRelease(ctx, id)
		if err != nil {
			return nil, err
		}
		v = wire.FromRelease(r)
	case "team":
		t, err := tx.LockTeam(ctx, author.Viewer, id)
		if err != nil {
			return nil, err
		}
		v = wire.FromTeam(t)
	case "field":
		f, err := tx.LockField(ctx, id)
		if err != nil {
			return nil, err
		}
		v = wire.FromField(f)
	case "automation":
		au, err := tx.LockAutomation(ctx, author.Viewer, id)
		if err != nil {
			return nil, err
		}
		v = wire.FromAutomation(au)
	case "initiative":
		in, err := tx.LockInitiative(ctx, author.Viewer, id)
		if err != nil {
			return nil, err
		}
		v = wire.FromInitiative(in)
	case "item_template":
		t, err := tx.LockItemTemplate(ctx, author.Viewer, id)
		if err != nil {
			return nil, err
		}
		v = wire.FromItemTemplate(t)
	case "intake":
		n, err := tx.LockIntake(ctx, author.Viewer, id)
		if err != nil {
			return nil, err
		}
		v = wire.FromIntake(n)
	case "view":
		w, err := tx.LockView(ctx, author.Viewer, id)
		if err != nil {
			return nil, err
		}
		v = wire.FromView(w)
	default:
		return nil, store.ErrNotFound
	}
	return asMap(v)
}

// camelKind turns a configured kind into the part of its mutations' names
// after the verb: "item_template" becomes "ItemTemplate".
func camelKind(kind string) string {
	var b strings.Builder
	for _, part := range strings.Split(kind, "_") {
		if part != "" {
			b.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
	}
	return b.String()
}

func asMap(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	return out, json.Unmarshal(raw, &out)
}
