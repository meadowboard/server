package system

import (
	"testing"
	"time"

	"github.com/meadowboard/server/internal/domain"
)

var (
	_ domain.Clock       = Clock{}
	_ domain.IDGenerator = UUIDv7{}
)

func TestUUIDv7_GeneratesVersion7IDsInTimeOrder(t *testing.T) {
	var gen UUIDv7
	prev := gen.NewID()
	for range 100 {
		id := gen.NewID()
		if id.Version() != 7 {
			t.Fatalf("version = %d, want 7", id.Version())
		}
		if id.String() <= prev.String() {
			t.Fatalf("%s is not after %s", id, prev)
		}
		prev = id
	}
}

func TestClock_ReturnsUTC(t *testing.T) {
	now := Clock{}.Now()
	if now.Location() != time.UTC {
		t.Fatalf("location = %v, want UTC", now.Location())
	}
}

func TestClock_HasMillisecondPrecision(t *testing.T) {
	if now := (Clock{}).Now(); now.Nanosecond()%int(time.Millisecond) != 0 {
		t.Fatalf("now = %v, want whole milliseconds", now)
	}
}
