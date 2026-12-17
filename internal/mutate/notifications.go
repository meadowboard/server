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

type notificationArchivedPayload struct {
	NotificationIDs []string  `json:"notification_ids"`
	ArchivedAt      time.Time `json:"archived_at"`
}

// archiveNotifications implements specs/mutations/archiveNotifications.md.
func archiveNotifications(ctx context.Context, m *Mutation) error {
	return setNotificationsArchived(ctx, m, true)
}

// unarchiveNotifications implements
// specs/mutations/unarchiveNotifications.md.
func unarchiveNotifications(ctx context.Context, m *Mutation) error {
	return setNotificationsArchived(ctx, m, false)
}

func setNotificationsArchived(ctx context.Context, m *Mutation, archive bool) error {
	var a markNotificationsUnreadArgs // the same args: notification_ids
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	var at *time.Time
	if archive {
		now := m.Now.UTC()
		at = &now
	}
	ids, err := m.Tx.SetNotificationsArchived(ctx, m.Caller.Actor.ID, a.NotificationIDs, at)
	if err != nil || len(ids) == 0 {
		return err
	}
	subject := store.Subject{Kind: "notification", ID: ids[0]}
	if archive {
		return m.EmitToPerson(ctx, "notification.archived", subject, m.Caller.Actor.ID,
			notificationArchivedPayload{NotificationIDs: ids, ArchivedAt: *at})
	}
	return m.EmitToPerson(ctx, "notification.unarchived", subject, m.Caller.Actor.ID,
		notificationUnreadPayload{NotificationIDs: ids})
}

// SnoozeLimit is how far ahead notifications may be snoozed.
const SnoozeLimit = 90 * 24 * time.Hour

type snoozeNotificationsArgs struct {
	NotificationIDs []string  `json:"notification_ids"`
	Until           time.Time `json:"until"`
}

type notificationSnoozedPayload struct {
	NotificationIDs []string  `json:"notification_ids"`
	SnoozedUntil    time.Time `json:"snoozed_until"`
}

// snoozeNotifications implements specs/mutations/snoozeNotifications.md.
func snoozeNotifications(ctx context.Context, m *Mutation) error {
	var a snoozeNotificationsArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	now := m.Now.UTC()
	until := a.Until.UTC()
	if !until.After(now) || until.After(now.Add(SnoozeLimit)) {
		return InvalidArg("until")
	}
	ids, err := m.Tx.SnoozeNotifications(ctx, m.Caller.Actor.ID, a.NotificationIDs, until)
	if err != nil || len(ids) == 0 {
		return err
	}
	return m.EmitToPerson(ctx, "notification.snoozed", store.Subject{Kind: "notification", ID: ids[0]},
		m.Caller.Actor.ID, notificationSnoozedPayload{NotificationIDs: ids, SnoozedUntil: until})
}

// unsnoozeNotifications implements specs/mutations/unsnoozeNotifications.md.
func unsnoozeNotifications(ctx context.Context, m *Mutation) error {
	var a markNotificationsUnreadArgs // the same args: notification_ids
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	ids, err := m.Tx.UnsnoozeNotifications(ctx, m.Caller.Actor.ID, a.NotificationIDs, m.Now.UTC())
	if err != nil || len(ids) == 0 {
		return err
	}
	return m.EmitToPerson(ctx, "notification.unsnoozed", store.Subject{Kind: "notification", ID: ids[0]},
		m.Caller.Actor.ID, notificationUnreadPayload{NotificationIDs: ids})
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
