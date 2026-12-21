package mutate

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type updateItemFieldsArgs struct {
	ItemID string `json:"item_id"`
	Fields struct {
		Title        *string         `json:"title"`
		BodyMD       *string         `json:"body_md"`
		Priority     *int            `json:"priority"`
		CycleID      json.RawMessage `json:"cycle_id"`
		ReleaseID    json.RawMessage `json:"release_id"`
		ParentItemID json.RawMessage `json:"parent_item_id"`
		StartOn      json.RawMessage `json:"start_on"`
		DueOn        json.RawMessage `json:"due_on"`
		Estimate     json.RawMessage `json:"estimate"`
	} `json:"fields"`
}

// nullableID decodes a field that is absent (nil), null (pointer to nil)
// or an id.
func nullableID(raw json.RawMessage) (**string, error) {
	if raw == nil {
		return nil, nil
	}
	var id *string
	if err := json.Unmarshal(raw, &id); err != nil {
		return nil, err
	}
	return &id, nil
}

// updateItemFields implements specs/mutations/updateItemFields.md.
func updateItemFields(ctx context.Context, m *Mutation) error {
	var a updateItemFieldsArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	cycleID, err := nullableID(a.Fields.CycleID)
	if err != nil {
		return InvalidArg("/fields/cycle_id")
	}
	releaseID, err := nullableID(a.Fields.ReleaseID)
	if err != nil {
		return InvalidArg("/fields/release_id")
	}
	parentID, err := nullableID(a.Fields.ParentItemID)
	if err != nil {
		return InvalidArg("/fields/parent_item_id")
	}
	startOn, err := nullableDate(a.Fields.StartOn)
	if err != nil {
		return InvalidArg("/fields/start_on")
	}
	dueOn, err := nullableDate(a.Fields.DueOn)
	if err != nil {
		return InvalidArg("/fields/due_on")
	}
	estimate, err := nullableEstimate(a.Fields.Estimate)
	if err != nil {
		return InvalidArg("/fields/estimate")
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}

	var c store.ItemChanges
	changes := map[string]fieldChange{}
	current := map[string]any{}
	if t := a.Fields.Title; t != nil {
		title := domain.NormalizeText(*t)
		if !domain.TextLengthBetween(title, 1, 500) {
			return InvalidArg("/fields/title")
		}
		current["title"] = it.Title
		if title != it.Title {
			c.Title, changes["title"] = &title, fieldChange{From: it.Title, To: title}
		}
	}
	if b := a.Fields.BodyMD; b != nil {
		body := domain.NormalizeMarkdown(*b)
		current["body_md"] = it.BodyMD
		if body != it.BodyMD {
			c.BodyMD, changes["body_md"] = &body, fieldChange{From: it.BodyMD, To: body}
		}
	}
	if p := a.Fields.Priority; p != nil {
		current["priority"] = it.Priority
		if *p != it.Priority {
			c.Priority, changes["priority"] = p, fieldChange{From: it.Priority, To: *p}
		}
	}
	if cycleID != nil {
		if id := *cycleID; id != nil {
			if p, ok, err := m.Tx.ProjectOfEntity(ctx, "cycles", *id); err != nil {
				return err
			} else if !ok || p != it.ProjectID {
				return m.Reject("cycle.not_in_project")
			}
		}
		current["cycle_id"] = wire.Nullable(it.CycleID)
		if deref(*cycleID) != it.CycleID {
			c.CycleID, changes["cycle_id"] = cycleID, fieldChange{From: wire.Nullable(it.CycleID), To: *cycleID}
		}
	}
	if releaseID != nil {
		if id := *releaseID; id != nil {
			if p, ok, err := m.Tx.ProjectOfEntity(ctx, "releases", *id); err != nil {
				return err
			} else if !ok || p != it.ProjectID {
				return m.Reject("release.not_in_project")
			}
		}
		current["release_id"] = wire.Nullable(it.ReleaseID)
		if deref(*releaseID) != it.ReleaseID {
			c.ReleaseID, changes["release_id"] = releaseID, fieldChange{From: wire.Nullable(it.ReleaseID), To: *releaseID}
		}
	}
	if parentID != nil {
		if id := *parentID; id != nil {
			if err := parentCheck(ctx, m, it, *id); err != nil {
				return err
			}
		}
		current["parent_item_id"] = wire.Nullable(it.ParentItemID)
		if deref(*parentID) != it.ParentItemID {
			c.ParentItemID, changes["parent_item_id"] = parentID, fieldChange{From: wire.Nullable(it.ParentItemID), To: *parentID}
		}
	}
	newStart, newDue := it.StartOn, it.DueOn
	if startOn != nil {
		newStart = *startOn
		current["start_on"] = wire.DatePtr(it.StartOn)
		if !sameDate(*startOn, it.StartOn) {
			c.StartOn, changes["start_on"] = startOn, fieldChange{From: wire.DatePtr(it.StartOn), To: wire.DatePtr(*startOn)}
		}
	}
	if dueOn != nil {
		newDue = *dueOn
		current["due_on"] = wire.DatePtr(it.DueOn)
		if !sameDate(*dueOn, it.DueOn) {
			c.DueOn, changes["due_on"] = dueOn, fieldChange{From: wire.DatePtr(it.DueOn), To: wire.DatePtr(*dueOn)}
			if r := it.Recurrence; r != nil {
				// The schedule counts from the new due day; without one,
				// the item stops repeating.
				var next *store.Recurrence
				if *dueOn != nil {
					next = &store.Recurrence{Frequency: r.Frequency, Interval: r.Interval, AnchorOn: (*dueOn).Format(time.DateOnly)}
				}
				c.Recurrence, changes["recurrence"] = &next, fieldChange{From: r, To: next}
			}
		}
	}
	if !domain.DatesInOrder(newStart, newDue) {
		return m.Reject("item.due_before_start")
	}
	if estimate != nil {
		current["estimate"] = it.Estimate
		if !sameInt(*estimate, it.Estimate) {
			if err := checkEstimateScale(ctx, m, it.ProjectID, *estimate); err != nil {
				return err
			}
			c.Estimate, changes["estimate"] = estimate, fieldChange{From: it.Estimate, To: *estimate}
		}
	}
	if err := checkConflicts(ctx, m, it, current); err != nil {
		return err
	}
	if len(changes) == 0 {
		return nil
	}
	version, err := m.Tx.UpdateItem(ctx, it.ID, c, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "item.updated", itemSubject(it), itemUpdatedPayload{Changes: changes, Version: version})
}

// nullableDate decodes a day field that is absent (nil), null (pointer
// to nil) or YYYY-MM-DD.
func nullableDate(raw json.RawMessage) (**time.Time, error) {
	if raw == nil {
		return nil, nil
	}
	var s *string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	d, err := parseOptionalDate(s)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// nullableEstimate decodes an estimate that is absent (nil), null
// (pointer to nil) or an integer from 0 to maxEstimate.
func nullableEstimate(raw json.RawMessage) (**int, error) {
	if raw == nil {
		return nil, nil
	}
	var n *int
	if err := json.Unmarshal(raw, &n); err != nil {
		return nil, err
	}
	if n != nil && (*n < 0 || *n > maxEstimate) {
		return nil, errors.New("estimate out of range")
	}
	return &n, nil
}

func sameDate(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func sameInt(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// parentCheck verifies that parentID can become the parent of it: a
// visible item of the same project that is not it or one of its
// descendants.
func parentCheck(ctx context.Context, m *Mutation, it store.Item, parentID string) error {
	parent, err := m.DB.GetItem(ctx, m.Caller.Viewer, parentID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && parent.ProjectID != it.ProjectID) {
		return m.Reject("item.parent_not_found")
	} else if err != nil {
		return err
	}
	cycle, err := m.Tx.IsAncestorOrSelf(ctx, it.ID, parentID)
	if err != nil {
		return err
	}
	if cycle {
		return m.Reject("item.parent_cycle")
	}
	return nil
}

type labelArgs struct {
	ItemID  string `json:"item_id"`
	LabelID string `json:"label_id"`
}

type labelSetChange struct {
	Added   []string `json:"added,omitempty"`
	Removed []string `json:"removed,omitempty"`
}

type labelUpdatedPayload struct {
	Changes map[string]labelSetChange `json:"changes"`
	Version int64                     `json:"version"`
}

// addLabel implements specs/mutations/addLabel.md.
func addLabel(ctx context.Context, m *Mutation) error {
	return changeLabel(ctx, m, true)
}

// removeLabel implements specs/mutations/removeLabel.md.
func removeLabel(ctx context.Context, m *Mutation) error {
	return changeLabel(ctx, m, false)
}

func changeLabel(ctx context.Context, m *Mutation, add bool) error {
	var a labelArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	p, ok, err := m.Tx.ProjectOfEntity(ctx, "labels", a.LabelID)
	switch {
	case err != nil:
		return err
	case !ok && add:
		return m.Reject("label.not_found")
	case !ok:
		// Removing a label that was deleted since already holds.
		if deleted, err := m.Tx.WasDeleted(ctx, "label", a.LabelID); err != nil || deleted {
			return err
		}
		return m.Reject("label.not_in_project")
	case p != it.ProjectID:
		return m.Reject("label.not_in_project")
	}
	var changed bool
	var change labelSetChange
	if add {
		parents, groups, err := m.Tx.LabelParents(ctx, []string{a.LabelID})
		if err != nil {
			return err
		}
		if len(groups) > 0 {
			return m.Reject("label.is_group")
		}
		// An item carries at most one label of a group: adding one takes
		// the others off.
		if parent, ok := parents[a.LabelID]; ok {
			siblings, err := m.Tx.ItemLabelsInGroup(ctx, it.ID, parent)
			if err != nil {
				return err
			}
			for _, s := range siblings {
				if s == a.LabelID {
					continue
				}
				if _, err := m.Tx.RemoveItemLabel(ctx, it.ID, s); err != nil {
					return err
				}
				change.Removed = append(change.Removed, s)
			}
		}
		changed, err = m.Tx.AddItemLabel(ctx, it.ID, a.LabelID, m.Now)
		if err != nil {
			return err
		}
		if changed {
			change.Added = []string{a.LabelID}
		}
		changed = changed || len(change.Removed) > 0
	} else {
		changed, err = m.Tx.RemoveItemLabel(ctx, it.ID, a.LabelID)
		change.Removed = []string{a.LabelID}
	}
	if err != nil || !changed {
		return err
	}
	version, err := m.Tx.UpdateItem(ctx, it.ID, store.ItemChanges{}, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "item.updated", itemSubject(it), labelUpdatedPayload{Changes: map[string]labelSetChange{"label_ids": change}, Version: version})
}
