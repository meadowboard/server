package mutate

import (
	"context"
	"errors"
	"net/http"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// timerOwner returns whose timer the caller controls: a person's own, or
// for an agent or app the one of the person it acts for. An app acting for
// itself has none.
func timerOwner(m *Mutation) (string, error) {
	person := principalOf(m)
	if m.Caller.Actor.Kind != "human" && person == m.Caller.Actor.ID {
		return "", Reject(http.StatusForbidden, "permission.denied")
	}
	return person, nil
}

// emitTimer emits a timer event to the person whose timer it is.
func emitTimer(ctx context.Context, m *Mutation, eventType, person string, payload any) error {
	return m.EmitToPerson(ctx, eventType, store.Subject{Kind: "actor", ID: person}, person, payload)
}

// timerStopped is the payload of timer.stopped.
type timerStopped struct {
	ItemID    string  `json:"item_id"`
	WorklogID *string `json:"worklog_id"`
}

// startTimer implements specs/mutations/startTimer.md.
func startTimer(ctx context.Context, m *Mutation) error {
	var a struct {
		ItemID string `json:"item_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	person, err := timerOwner(m)
	if err != nil {
		return err
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	running, err := m.Tx.LockWorkTimer(ctx, m.Caller.Viewer, person)
	switch {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		return err
	case running.ItemID == it.ID:
		return nil
	case running.Visible || person != m.Caller.Actor.ID:
		// An agent may see less than the person it acts for, so a timer
		// hidden from it can still be running for them.
		return m.Reject("timer.already_running")
	default:
		// The person can no longer see its item, so to them it isn't
		// running.
		if _, err := m.Tx.DeleteWorkTimer(ctx, person, running.ItemID); err != nil {
			return err
		}
	}
	t := store.WorkTimer{ActorID: person, ItemID: it.ID, StartedAt: m.Now}
	started, err := m.Tx.InsertWorkTimer(ctx, t)
	if err != nil {
		return err
	}
	if !started {
		// Another device started one at the same moment.
		return m.Reject("timer.already_running")
	}
	return emitTimer(ctx, m, "timer.started", person, struct {
		Timer wire.WorkTimer `json:"timer"`
	}{wire.FromWorkTimer(t)})
}

// stopTimer implements specs/mutations/stopTimer.md.
func stopTimer(ctx context.Context, m *Mutation) error {
	var a struct {
		ItemID    string `json:"item_id"`
		WorklogID string `json:"worklog_id"`
		SpentOn   string `json:"spent_on"`
		Note      string `json:"note"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	spentOn, note, err := worklogDetails(a.SpentOn, a.Note)
	if err != nil {
		return err
	}
	person, err := timerOwner(m)
	if err != nil {
		return err
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	running, err := m.Tx.LockWorkTimer(ctx, m.Caller.Viewer, person)
	if errors.Is(err, store.ErrNotFound) || (err == nil && running.ItemID != it.ID) {
		return m.Reject("timer.not_running")
	}
	if err != nil {
		return err
	}
	minutes, ok := domain.TimerMinutes(running.StartedAt, m.Now)
	if !ok {
		return m.Reject("timer.too_long")
	}
	if err := addWorklog(ctx, m, it, a.WorklogID, person, minutes, spentOn, note); err != nil {
		return err
	}
	if _, err := m.Tx.DeleteWorkTimer(ctx, person, it.ID); err != nil {
		return err
	}
	return emitTimer(ctx, m, "timer.stopped", person, timerStopped{ItemID: it.ID, WorklogID: &a.WorklogID})
}

// discardTimer implements specs/mutations/discardTimer.md. It doesn't look
// at the item, so a person can discard a timer whatever became of it.
func discardTimer(ctx context.Context, m *Mutation) error {
	var a struct {
		ItemID string `json:"item_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	person, err := timerOwner(m)
	if err != nil {
		return err
	}
	removed, err := m.Tx.DeleteWorkTimer(ctx, person, a.ItemID)
	if err != nil || !removed {
		return err
	}
	return emitTimer(ctx, m, "timer.stopped", person, timerStopped{ItemID: a.ItemID})
}
