package domain

import "time"

// MaxWorklogMinutes is the most time one worklog holds: a day.
const MaxWorklogMinutes = 1440

// TimerMinutes returns the minutes a timer that ran from started to
// stopped logs: rounded to the nearest minute, but at least one. It
// reports false when that is more than one worklog holds.
func TimerMinutes(started, stopped time.Time) (int, bool) {
	ran := stopped.Sub(started)
	if ran > MaxWorklogMinutes*time.Minute {
		return 0, false
	}
	return max(1, int(ran.Round(time.Minute)/time.Minute)), true
}
