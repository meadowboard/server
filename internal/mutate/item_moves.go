package mutate

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/domain/rank"
	"github.com/meadowboard/server/internal/store"
)

type moveItemArgs struct {
	ItemID      string          `json:"item_id"`
	ProjectID   string          `json:"project_id"`
	AfterItemID json.RawMessage `json:"after_item_id"`
}

type labelRemoval struct {
	Removed []string `json:"removed"`
}

// moveItem implements specs/mutations/moveItem.md.
func moveItem(ctx context.Context, m *Mutation) error {
	var a moveItemArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	after, err := nullableID(a.AfterItemID)
	if err != nil {
		return InvalidArg("/after_item_id")
	}
	if a.ProjectID == "" && after == nil {
		return InvalidArg("")
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	target := it.ProjectID
	if a.ProjectID != "" && a.ProjectID != it.ProjectID {
		p, err := lockOpenProject(ctx, m, a.ProjectID)
		if err != nil {
			return err
		}
		target = p.ID
		if err := checkConflict(ctx, m, it, "project_id", it.ProjectID); err != nil {
			return err
		}
	}
	moving := target != it.ProjectID

	newRank := it.Rank
	switch {
	case after != nil:
		if newRank, err = rankAfter(ctx, m, it, target, *after); err != nil {
			return err
		}
	case moving:
		last, err := m.Tx.LastRank(ctx, target)
		if err != nil {
			return err
		}
		if newRank, err = rank.Between(last, ""); err != nil {
			return err
		}
	}

	if !moving {
		if newRank == it.Rank {
			return nil
		}
		version, err := m.Tx.UpdateItem(ctx, it.ID, store.ItemChanges{Rank: &newRank}, m.Now)
		if err != nil {
			return err
		}
		return m.Emit(ctx, "item.updated", itemSubject(it), itemUpdatedPayload{
			Changes: map[string]fieldChange{"rank": {From: it.Rank, To: newRank}}, Version: version,
		})
	}

	// Children stay in the old project and lose their parent.
	if err := detachChildren(ctx, m, it); err != nil {
		return err
	}
	statusID, err := mapStatus(ctx, m, it.StatusID, target)
	if err != nil {
		return err
	}
	number, err := m.Tx.TakeItemNumber(ctx, target)
	if err != nil {
		return err
	}
	restricted := it.Confidential || (it.EmbargoUntil != nil && it.EmbargoUntil.After(m.Now))
	loses, err := assigneeLosesAccess(ctx, m, it, target, restricted)
	if err != nil {
		return err
	}
	version, err := m.Tx.MoveItem(ctx, it.ID, target, number, newRank, statusID, m.Now)
	if err != nil {
		return err
	}
	if loses {
		if version, err = unassign(ctx, m, it.ID); err != nil {
			return err
		}
	}
	changes := map[string]any{
		"project_id": fieldChange{From: it.ProjectID, To: target},
		"number":     fieldChange{From: it.Number, To: number},
		"rank":       fieldChange{From: it.Rank, To: newRank},
	}
	if statusID != it.StatusID {
		changes["status_id"] = fieldChange{From: it.StatusID, To: statusID}
		changes["status_changed_at"] = statusChangedAt(it, m.Now)
	}
	if it.CycleID != "" {
		changes["cycle_id"] = fieldChange{From: it.CycleID, To: nil}
	}
	if it.ReleaseID != "" {
		changes["release_id"] = fieldChange{From: it.ReleaseID, To: nil}
	}
	if it.ParentItemID != "" {
		changes["parent_item_id"] = fieldChange{From: it.ParentItemID, To: nil}
	}
	if len(it.LabelIDs) > 0 {
		changes["label_ids"] = labelRemoval{Removed: it.LabelIDs}
	}
	if loses {
		changes["assignee_actor_id"] = fieldChange{From: it.AssigneeActorID, To: nil}
	}
	moved := it
	moved.ProjectID = target
	return m.Emit(ctx, "item.updated", itemSubject(moved), struct {
		Changes map[string]any `json:"changes"`
		Version int64          `json:"version"`
	}{changes, version})
}

// rankAfter returns a rank placing it directly after the anchor item of
// project target, or first when anchor is nil.
func rankAfter(ctx context.Context, m *Mutation, it store.Item, target string, anchor *string) (string, error) {
	prev := ""
	if anchor != nil {
		a, err := m.DB.GetItem(ctx, m.Caller.Viewer, *anchor)
		if errors.Is(err, store.ErrNotFound) || (err == nil && (a.ProjectID != target || a.ID == it.ID)) {
			return "", m.Reject("item.anchor_not_found")
		} else if err != nil {
			return "", err
		}
		prev = a.Rank
	}
	next, err := m.Tx.RankAfter(ctx, target, prev, it.ID)
	if err != nil {
		return "", err
	}
	if prev == "" && it.ProjectID == target && next == "" {
		return it.Rank, nil // the only item stays where it is
	}
	return rank.Between(prev, next)
}

// mapStatus returns the first status of the target project in the same
// category as statusID, or in its stand-in category when the target has
// none (specs/data-model.md).
func mapStatus(ctx context.Context, m *Mutation, statusID, target string) (string, error) {
	category, err := m.Tx.StatusCategory(ctx, statusID)
	if err != nil {
		return "", err
	}
	id, err := m.Tx.FirstStatusInCategory(ctx, target, category)
	if err != nil {
		return "", err
	}
	if id == "" && domain.StandInCategory(category) != category {
		if id, err = m.Tx.FirstStatusInCategory(ctx, target, domain.StandInCategory(category)); err != nil {
			return "", err
		}
	}
	if id == "" {
		return "", errors.New("mutate: target project has no status in category " + category)
	}
	return id, nil
}

// detachChildren clears the parent of every child of it, each with its
// own item.updated event.
func detachChildren(ctx context.Context, m *Mutation, it store.Item) error {
	children, err := m.Tx.ChildItems(ctx, it.ID)
	if err != nil {
		return err
	}
	var none *string
	for _, id := range children {
		version, err := m.Tx.UpdateItem(ctx, id, store.ItemChanges{ParentItemID: &none}, m.Now)
		if err != nil {
			return err
		}
		subject := store.Subject{Kind: "item", ID: id, ProjectID: it.ProjectID}
		if err := m.Emit(ctx, "item.updated", subject, itemUpdatedPayload{
			Changes: map[string]fieldChange{"parent_item_id": {From: it.ID, To: nil}}, Version: version,
		}); err != nil {
			return err
		}
	}
	return nil
}

type deleteItemArgs struct {
	ItemID string `json:"item_id"`
}

// deleteItem implements specs/mutations/deleteItem.md.
func deleteItem(ctx context.Context, m *Mutation) error {
	var a deleteItemArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	it, err := lockItem(ctx, m, a.ItemID)
	var r *Rejection
	if errors.As(err, &r) && r.HTTPStatus == http.StatusNotFound && r.ReasonKey == "item.not_found" {
		// Deleting again is applied without an event, so offline queues
		// that both delete an item agree.
		if deleted, err := m.Tx.WasDeleted(ctx, "item", a.ItemID); err != nil || deleted {
			return err
		}
	}
	if err != nil {
		return err
	}
	if base := m.Request.Base; base != nil && base.ItemVersion != nil && *base.ItemVersion < it.Version {
		changed, err := m.Tx.ItemChangedSince(ctx, it.ID, *base.ItemVersion, author(m))
		if err != nil {
			return err
		}
		if changed {
			return &Conflict{SubjectID: it.ID, Current: map[string]any{"version": it.Version}}
		}
	}
	if err := detachChildren(ctx, m, it); err != nil {
		return err
	}
	if err := m.Tx.DeleteItem(ctx, it.ID); err != nil {
		return err
	}
	return m.Emit(ctx, "item.deleted", itemSubject(it), struct{}{})
}

type itemIDArgs struct {
	ItemID string `json:"item_id"`
}

// archiveItem implements specs/mutations/archiveItem.md.
func archiveItem(ctx context.Context, m *Mutation) error {
	return setItemArchived(ctx, m, true)
}

// unarchiveItem implements specs/mutations/unarchiveItem.md.
func unarchiveItem(ctx context.Context, m *Mutation) error {
	return setItemArchived(ctx, m, false)
}

// setItemArchived archives or restores an item. A step that finds the
// item already in that state is applied without an event, so the
// mutations commute.
func setItemArchived(ctx context.Context, m *Mutation, archive bool) error {
	var a itemIDArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	if (it.ArchivedAt != nil) == archive {
		return nil
	}
	var at *time.Time
	if archive {
		now := m.Now.UTC().Truncate(time.Microsecond) // as stored
		at = &now
	}
	version, err := m.Tx.UpdateItem(ctx, it.ID, store.ItemChanges{ArchivedAt: &at}, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "item.updated", itemSubject(it), itemUpdatedPayload{
		Changes: map[string]fieldChange{"archived_at": {From: it.ArchivedAt, To: at}}, Version: version,
	})
}
