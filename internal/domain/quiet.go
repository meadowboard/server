package domain

import (
	"fmt"
	"time"
)

// QuietHours is a daily window, in a time zone, in which nothing is pushed
// to a person's devices (specs/notifications.md, Push delivery). Start and
// End are times of day as "HH:MM"; a window whose end is not after its
// start runs over midnight, such as 22:00 to 07:00.
type QuietHours struct {
	Start    string
	End      string
	TimeZone *time.Location
}

// ParseClock reads a time of day as "HH:MM", 00:00 to 23:59, and returns
// it in minutes after midnight.
func ParseClock(s string) (int, error) {
	bad := fmt.Errorf("domain: time of day %q is not HH:MM", s)
	if len(s) != 5 || s[2] != ':' {
		return 0, bad
	}
	for _, i := range []int{0, 1, 3, 4} {
		if s[i] < '0' || s[i] > '9' {
			return 0, bad
		}
	}
	h := int(s[0]-'0')*10 + int(s[1]-'0')
	m := int(s[3]-'0')*10 + int(s[4]-'0')
	if h > 23 || m > 59 {
		return 0, bad
	}
	return h*60 + m, nil
}

// Contains reports whether the instant falls inside the window, read on
// the wall clock of the window's time zone. The start is inside and the
// end is not. A window whose start and end are equal is empty.
func (q QuietHours) Contains(at time.Time) bool {
	start, err := ParseClock(q.Start)
	if err != nil {
		return false
	}
	end, err := ParseClock(q.End)
	if err != nil || start == end || q.TimeZone == nil {
		return false
	}
	local := at.In(q.TimeZone)
	now := local.Hour()*60 + local.Minute()
	if start < end {
		return now >= start && now < end
	}
	return now >= start || now < end
}
