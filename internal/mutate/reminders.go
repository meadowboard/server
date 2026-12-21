package mutate

import (
	"context"
	"errors"
	"time"

	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
)

// Remind writes the due-date reminder of kind (store.DueSoon or
// store.Overdue) for an item's due day, with the notifications it calls
// for (specs/notifications.md, Due dates). It writes nothing when the item
// is no longer due for it, and reports whether it wrote one.
func (e *Executor) Remind(ctx context.Context, itemID, kind string, dueOn time.Time) (bool, error) {
	now := e.Clock.Now()
	wrote := false
	err := e.DB.InTx(ctx, func(tx *store.Tx) error {
		item, ok, err := tx.LockDueItem(ctx, itemID, kind, dueOn)
		if err != nil || !ok {
			return err
		}
		actorID, principalID, known, err := tx.DueOnSetter(ctx, itemID)
		if err != nil {
			return err
		}
		if !known {
			actorID, principalID = item.CreatedBy, item.CreatedBy
		}
		actor, err := e.DB.GetActor(ctx, actorID)
		if errors.Is(err, store.ErrNotFound) {
			actor = store.Actor{ID: actorID}
		} else if err != nil {
			return err
		}
		m := &Mutation{Tx: tx, DB: e.DB, RoleOf: e.RoleOf, Spec: &spec.Mutation{}, Now: now, ids: e.IDs, exec: e, serverWritten: true,
			Caller: Caller{Actor: actor, Viewer: store.Viewer{ActorID: actorID, PrincipalID: principalID, Now: now}}}
		subject := store.Subject{Kind: "item", ID: itemID, ProjectID: item.ProjectID}
		if err := m.emit(ctx, "item."+kind, subject, struct {
			DueOn string `json:"due_on"`
		}{dueOn.Format(time.DateOnly)}); err != nil {
			return err
		}
		wrote = true
		return tx.InsertDueReminder(ctx, itemID, kind, dueOn, m.lastSeq, now)
	})
	return wrote, err
}
