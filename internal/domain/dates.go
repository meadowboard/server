package domain

import "time"

// DatesInOrder reports whether an item's due day is not before its start
// day. Either may be missing, which is always in order.
func DatesInOrder(start, due *time.Time) bool {
	return start == nil || due == nil || !due.Before(*start)
}
