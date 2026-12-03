package wire

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/store"
)

func TestTimesAreUTC(t *testing.T) {
	prague := time.FixedZone("CET", 3600)
	at := time.Date(2026, 12, 3, 2, 0, 0, 123_000_000, prague)
	b, err := json.Marshal(FromProject(store.Project{CreatedAt: at, UpdatedAt: at, ArchivedAt: &at}))
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"created_at", "updated_at", "archived_at"} {
		if !strings.Contains(string(b), `"`+field+`":"2026-12-03T01:00:00.123Z"`) {
			t.Errorf("%s not in UTC: %s", field, b)
		}
	}
}
