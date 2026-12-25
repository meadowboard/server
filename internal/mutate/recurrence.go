package mutate

import (
	"context"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/domain/rank"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type setItemRecurrenceArgs struct {
	ItemID     string `json:"item_id"`
	Recurrence *struct {
		Frequency string `json:"frequency"`
		Interval  *int   `json:"interval"`
	} `json:"recurrence"`
}

// setItemRecurrence implements specs/mutations/setItemRecurrence.md.
func setItemRecurrence(ctx context.Context, m *Mutation) error {
	var a setItemRecurrenceArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	var next *store.Recurrence
	if r := a.Recurrence; r != nil {
		interval := 1
		if r.Interval != nil {
			interval = *r.Interval
		}
		if !domain.ValidRecurrence(r.Frequency, interval) {
			return InvalidArg("/recurrence")
		}
		next = &store.Recurrence{Frequency: r.Frequency, Interval: interval}
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	if it.ArchivedAt != nil {
		return m.Reject("item.archived")
	}
	if err := checkConflict(ctx, m, it, "recurrence", it.Recurrence); err != nil {
		return err
	}
	if next != nil {
		if it.DueOn == nil {
			return m.Reject("item.recurrence_needs_due_day")
		}
		next.AnchorOn = it.DueOn.Format(time.DateOnly)
		if r := it.Recurrence; r != nil && r.Frequency == next.Frequency && r.Interval == next.Interval {
			return nil
		}
	} else if it.Recurrence == nil {
		return nil
	}
	version, err := m.Tx.UpdateItem(ctx, it.ID, store.ItemChanges{Recurrence: &next}, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "item.updated", itemSubject(it), itemUpdatedPayload{
		Changes: map[string]fieldChange{"recurrence": {From: it.Recurrence, To: next}}, Version: version,
	})
}

// recurOnClose returns whether moving a recurring item to statusID ends
// its occurrence: the status is done or cancelled.
func recurOnClose(ctx context.Context, m *Mutation, it store.Item, statusID string) (bool, error) {
	if it.Recurrence == nil {
		return false, nil
	}
	category, err := m.Tx.StatusCategory(ctx, statusID)
	if err != nil {
		return false, err
	}
	return category == "done" || category == "cancelled", nil
}

// createNextOccurrence creates the next occurrence of a recurring item
// whose occurrence just ended (specs/mutations/setItemRecurrence.md, The
// next occurrence), with its events.
func createNextOccurrence(ctx context.Context, m *Mutation, it store.Item) error {
	r := it.Recurrence
	anchor, err := time.Parse(time.DateOnly, r.AnchorOn)
	if err != nil {
		return err
	}
	settings, err := m.DB.Settings(ctx)
	if err != nil {
		return err
	}
	loc, err := time.LoadLocation(settings.Timezone)
	if err != nil {
		loc = time.UTC
	}
	local := m.Now.In(loc)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	schedule := domain.Recurrence{Frequency: r.Frequency, Interval: r.Interval, AnchorOn: anchor}
	due := schedule.NextDueOn(*it.DueOn, today)
	var start *time.Time
	if it.StartOn != nil {
		s := due.Add(it.StartOn.Sub(*it.DueOn))
		start = &s
	}
	statusID, err := m.Tx.FirstStatusInCategory(ctx, it.ProjectID, "todo")
	if err != nil {
		return err
	}
	number, err := m.Tx.TakeItemNumber(ctx, it.ProjectID)
	if err != nil {
		return err
	}
	last, err := m.Tx.LastRank(ctx, it.ProjectID)
	if err != nil {
		return err
	}
	position, err := rank.Between(last, "")
	if err != nil {
		return err
	}
	next := store.Item{
		ID: m.NewID(), ProjectID: it.ProjectID, Number: number, Title: it.Title, BodyMD: it.BodyMD, StatusID: statusID,
		Priority: it.Priority, AssigneeActorID: it.AssigneeActorID, ParentItemID: it.ParentItemID, StartOn: start, DueOn: &due,
		Estimate: it.Estimate, Rank: position, Confidential: it.Confidential, LabelIDs: it.LabelIDs, Recurrence: r,
		CreatedBy: m.Caller.Actor.ID, CreatedAt: m.Now, UpdatedAt: m.Now, StatusChangedAt: m.Now, Version: 1,
	}
	if err := m.Tx.InsertItem(ctx, next); err != nil {
		return err
	}
	if err := m.Emit(ctx, "item.created", itemSubject(next), itemCreatedPayload{Item: wire.FromItem(next)}); err != nil {
		return err
	}
	grants, err := m.Tx.ItemAccessList(ctx, it.ID)
	if err != nil {
		return err
	}
	for _, actorID := range grants {
		if _, err := m.Tx.GrantItemAccess(ctx, next.ID, actorID, m.Caller.Actor.ID, m.Now); err != nil {
			return err
		}
		if err := m.Emit(ctx, "item.access_granted", itemSubject(next), itemAccessPayload{ActorID: actorID}); err != nil {
			return err
		}
	}
	return nil
}
