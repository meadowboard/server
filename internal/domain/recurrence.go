package domain

import "time"

// Recurrence frequencies (specs/mutations/setItemRecurrence.md).
const (
	Daily   = "daily"
	Weekly  = "weekly"
	Monthly = "monthly"
	Yearly  = "yearly"
)

// MaxRecurrenceInterval is the largest number of days, weeks, months or
// years between two occurrences.
const MaxRecurrenceInterval = 99

// Recurrence is how an item repeats: its occurrences fall on AnchorOn
// plus a whole number of intervals.
type Recurrence struct {
	Frequency string
	Interval  int
	AnchorOn  time.Time // a date at midnight UTC
}

// ValidRecurrence reports whether frequency and interval make a rule.
func ValidRecurrence(frequency string, interval int) bool {
	switch frequency {
	case Daily, Weekly, Monthly, Yearly:
		return interval >= 1 && interval <= MaxRecurrenceInterval
	}
	return false
}

// Occurrence returns the schedule's n-th day after its anchor. A monthly
// or yearly day that a month doesn't have falls on that month's last day.
func (r Recurrence) Occurrence(n int) time.Time {
	a := r.AnchorOn
	switch r.Frequency {
	case Daily:
		return a.AddDate(0, 0, n*r.Interval)
	case Weekly:
		return a.AddDate(0, 0, 7*n*r.Interval)
	case Monthly:
		return addMonthsClamped(a, n*r.Interval)
	default:
		return addMonthsClamped(a, 12*n*r.Interval)
	}
}

// NextDueOn returns the first day of the schedule that is after the
// finished occurrence's due day and not before today.
func (r Recurrence) NextDueOn(after, today time.Time) time.Time {
	// Start near the answer instead of at the anchor, so a daily schedule
	// with an old anchor doesn't walk through every day since.
	from := after
	if today.After(from) {
		from = today
	}
	n := 1
	if days := int(from.Sub(r.AnchorOn).Hours() / 24); days > 0 {
		switch r.Frequency {
		case Daily:
			n = days / r.Interval
		case Weekly:
			n = days / (7 * r.Interval)
		case Monthly:
			n = days / (31 * r.Interval)
		default:
			n = days / (366 * r.Interval)
		}
		n = max(n-1, 1)
	}
	for ; ; n++ {
		d := r.Occurrence(n)
		if d.After(after) && !d.Before(today) {
			return d
		}
	}
}

// addMonthsClamped adds months to a date, keeping its day of the month
// unless the target month is shorter.
func addMonthsClamped(d time.Time, months int) time.Time {
	first := time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, months, 0)
	last := first.AddDate(0, 1, -1).Day()
	return time.Date(first.Year(), first.Month(), min(d.Day(), last), 0, 0, 0, 0, time.UTC)
}
