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

type markNotificationsUnreadArgs struct {
	NotificationIDs []string `json:"notification_ids"`
}

type notificationUnreadPayload struct {
	NotificationIDs []string `json:"notification_ids"`
}

// markNotificationsUnread implements specs/mutations/markNotificationsUnread.md.
func markNotificationsUnread(ctx context.Context, m *Mutation) error {
	var a markNotificationsUnreadArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	ids, err := m.Tx.MarkNotificationsUnread(ctx, m.Caller.Actor.ID, a.NotificationIDs)
	if err != nil || len(ids) == 0 {
		return err
	}
	return m.EmitToPerson(ctx, "notification.unread", store.Subject{Kind: "notification", ID: ids[0]}, m.Caller.Actor.ID,
		notificationUnreadPayload{NotificationIDs: ids})
}

type setNotificationPreferencesArgs struct {
	Push map[string]bool `json:"push"`
}

type notificationPreferencesPayload struct {
	Push map[string]bool `json:"push"`
}

// setNotificationPreferences implements
// specs/mutations/setNotificationPreferences.md.
func setNotificationPreferences(ctx context.Context, m *Mutation) error {
	var a setNotificationPreferencesArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	push, changed, err := m.Tx.SetPushPreferences(ctx, m.Caller.Actor.ID, a.Push, m.Now)
	if err != nil || !changed {
		return err
	}
	return m.EmitToPerson(ctx, "notification.preferences_changed", store.Subject{Kind: "actor", ID: m.Caller.Actor.ID}, m.Caller.Actor.ID,
		notificationPreferencesPayload{Push: push})
}
