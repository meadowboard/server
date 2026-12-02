// Package domaintest provides deterministic clocks and ID generators for
// tests.
package domaintest

import (
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
)

// FixedClock always returns the same time until it is advanced.
type FixedClock struct {
	mu  sync.Mutex
	now time.Time
}

// NewFixedClock returns a clock frozen at t.
func NewFixedClock(t time.Time) *FixedClock { return &FixedClock{now: t.UTC()} }

// Now returns the clock's current time.
func (c *FixedClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance moves the clock forward by d.
func (c *FixedClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// SequentialIDs returns UUIDs that end in 1, 2, 3, … so tests can predict
// them. They are valid UUIDv7 values.
type SequentialIDs struct {
	mu   sync.Mutex
	next uint64
}

// NewID returns the next ID in the sequence.
func (s *SequentialIDs) NewID() uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	return uuid.MustParse(fmt.Sprintf("01900000-0000-7000-8000-%012x", s.next))
}
