package domain

import "time"

// DatesInOrder reports whether an item's due day is not before its start
// day. Either may be missing, which is always in order.
func DatesInOrder(start, due *time.Time) bool {
	return start == nil || due == nil || !due.Before(*start)
}

// ReminderHour is the hour of the day, in the workspace's time zone, from
// which the day's due-date reminders are written (specs/notifications.md,
// Due dates).
const ReminderHour = 9

// ReminderDays returns, for the moment now in the workspace's time zone
// loc, the due day whose items get item.due_soon (tomorrow) and the one
// whose items get item.overdue (yesterday), as dates at midnight UTC like
// stored due days. ok is false before ReminderHour, when nothing is due
// yet.
func ReminderDays(now time.Time, loc *time.Location) (dueSoon, overdue time.Time, ok bool) {
	local := now.In(loc)
	if local.Hour() < ReminderHour {
		return time.Time{}, time.Time{}, false
	}
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	return today.AddDate(0, 0, 1), today.AddDate(0, 0, -1), true
}
