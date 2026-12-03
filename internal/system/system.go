// Package system provides the real implementations of the clock and ID
// generator that internal/domain takes as dependencies.
package system

import (
	"time"

	"github.com/google/uuid"
)

// Clock reads the wall clock, in UTC.
type Clock struct{}

// Now returns the current time in UTC, truncated to milliseconds, the
// precision of times the server sets (specs/api-conventions.md).
func (Clock) Now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

// UUIDv7 generates time-ordered UUIDv7 IDs (RFC 9562).
type UUIDv7 struct{}

// NewID returns a new UUIDv7. It panics only if the system's random
// source fails, which the Go runtime treats as fatal anyway.
func (UUIDv7) NewID() uuid.UUID { return uuid.Must(uuid.NewV7()) }
