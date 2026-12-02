package domaintest

import (
	"testing"
	"time"

	"github.com/meadowboard/server/internal/domain"
)

var (
	_ domain.Clock       = (*FixedClock)(nil)
	_ domain.IDGenerator = (*SequentialIDs)(nil)
)

func TestSequentialIDs(t *testing.T) {
	var ids SequentialIDs
	if got := ids.NewID().String(); got != "01900000-0000-7000-8000-000000000001" {
		t.Fatalf("first id = %s", got)
	}
	if got := ids.NewID().String(); got != "01900000-0000-7000-8000-000000000002" {
		t.Fatalf("second id = %s", got)
	}
}

func TestFixedClock(t *testing.T) {
	start := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	c := NewFixedClock(start)
	c.Advance(time.Minute)
	if got := c.Now(); !got.Equal(start.Add(time.Minute)) {
		t.Fatalf("now = %v", got)
	}
}
