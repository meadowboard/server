package mutate

import (
	"context"
	"time"

	"github.com/meadowboard/server/internal/store"
)

type markNotificationsReadArgs struct {
	NotificationIDs []string   `json:"notification_ids"`
	UpTo            *time.Time `json:"up_to"`
}

type notificationReadPayload struct {
	NotificationIDs []string  `json:"notification_ids"`
	ReadAt          time.Time `json:"read_at"`
}

// markNotificationsRead implements specs/mutations/markNotificationsRead.md.
func markNotificationsRead(ctx context.Context, m *Mutation) error {
	var a markNotificationsReadArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	ids, err := m.Tx.MarkNotificationsRead(ctx, m.Caller.Actor.ID, a.NotificationIDs, a.UpTo, m.Now)
	if err != nil || len(ids) == 0 {
		return err
	}
	return m.EmitToPerson(ctx, "notification.read", store.Subject{Kind: "notification", ID: ids[0]}, m.Caller.Actor.ID,
		notificationReadPayload{NotificationIDs: ids, ReadAt: m.Now.UTC()})
}
