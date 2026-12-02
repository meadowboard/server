package domain

import (
	"time"

	"github.com/google/uuid"
)

// Clock tells the current time. Domain code never reads the wall clock
// directly; callers pass a Clock so tests can freeze time.
type Clock interface {
	Now() time.Time
}

// IDGenerator makes new IDs. Production code uses UUIDv7; tests use a
// deterministic sequence.
type IDGenerator interface {
	NewID() uuid.UUID
}
