package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	humanID = "0193a5e0-0000-7000-8000-00000000a001"
	agentID = "0193a5e0-0000-7000-8000-00000000a002"
	itemID  = "0193a5e0-0000-7000-8000-00000000c001"
)

func TestWorkspaceMigrations_ApplyToAnEmptyDatabase(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)

	if _, err := db.Migrate(ctx, WorkspaceMigrations); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	for _, table := range []string{"actors", "events", "outbox"} {
		var exists bool
		if err := db.pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil || !exists {
			t.Errorf("table %s exists = %v (err %v), want it created", table, exists, err)
		}
	}
}

func TestAppendEvent_WritesTheChangeEventAndOutboxRowsTogether(t *testing.T) {
	ctx := context.Background()
	db := migratedWorkspace(t)

	var seq int64
	err := db.InTx(ctx, func(tx *Tx) error {
		if err := tx.exec(ctx, "CREATE TABLE probe_items (id uuid PRIMARY KEY, title text)"); err != nil {
			return err
		}
		if err := tx.exec(ctx, "INSERT INTO probe_items VALUES ($1, 'Write the docs')", itemID); err != nil {
			return err
		}
		var err error
		seq, err = tx.AppendEvent(ctx, testEvent(1, "webhook:triage", "webhook:sync"))
		return err
	})
	if err != nil {
		t.Fatalf("InTx: %v", err)
	}

	events, err := db.EventsAfter(ctx, 0, 10)
	if err != nil {
		t.Fatalf("EventsAfter: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	got := events[0]
	want := testEvent(1)
	if got.Seq != seq || got.ID != want.ID || got.Type != want.Type || got.SchemaVersion != 1 ||
		got.ActorID != agentID || got.OnBehalfOfID != humanID || got.Subject != want.Subject ||
		got.Mutation == nil || *got.Mutation != *want.Mutation || !got.OccurredAt.Equal(want.OccurredAt) {
		t.Fatalf("event = %+v, want it to match %+v with seq %d", got, want, seq)
	}
	assertJSONEqual(t, got.Payload, want.Payload)

	if targets := outboxTargets(t, db, seq); strings.Join(targets, ",") != "webhook:sync,webhook:triage" {
		t.Fatalf("outbox targets = %v, want webhook:sync and webhook:triage", targets)
	}
}

func TestAppendEvent_RollsBackWithTheChange(t *testing.T) {
	ctx := context.Background()
	db := migratedWorkspace(t)
	errLater := errors.New("a later step failed")

	err := db.InTx(ctx, func(tx *Tx) error {
		if _, err := tx.AppendEvent(ctx, testEvent(1, "webhook:triage")); err != nil {
			return err
		}
		return errLater
	})
	if !errors.Is(err, errLater) {
		t.Fatalf("InTx error = %v, want %v", err, errLater)
	}
	if n := countRows(t, db, "events"); n != 0 {
		t.Fatalf("events after rollback = %d, want 0", n)
	}
	if n := countRows(t, db, "outbox"); n != 0 {
		t.Fatalf("outbox rows after rollback = %d, want 0", n)
	}
}

func TestAppendEvent_RejectsEventsWithoutProvenance(t *testing.T) {
	ctx := context.Background()
	db := migratedWorkspace(t)

	tests := []struct {
		name   string
		mutate func(*NewEvent)
	}{
		{name: "no ID", mutate: func(e *NewEvent) { e.ID = "" }},
		{name: "no type", mutate: func(e *NewEvent) { e.Type = "" }},
		{name: "no actor", mutate: func(e *NewEvent) { e.ActorID = "" }},
		{name: "no on_behalf_of", mutate: func(e *NewEvent) { e.OnBehalfOfID = "" }},
		{name: "no subject", mutate: func(e *NewEvent) { e.Subject = Subject{} }},
		{name: "no time", mutate: func(e *NewEvent) { e.OccurredAt = time.Time{} }},
		{name: "schema version 0", mutate: func(e *NewEvent) { e.SchemaVersion = 0 }},
		{name: "payload is not JSON", mutate: func(e *NewEvent) { e.Payload = json.RawMessage("{") }},
		{name: "unknown actor", mutate: func(e *NewEvent) { e.ActorID = "0193a5e0-0000-7000-8000-00000000ffff" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := testEvent(1)
			tt.mutate(&e)
			err := db.InTx(ctx, func(tx *Tx) error {
				_, err := tx.AppendEvent(ctx, e)
				return err
			})
			if err == nil {
				t.Fatal("AppendEvent succeeded, want an error")
			}
		})
	}
	if n := countRows(t, db, "events"); n != 0 {
		t.Fatalf("events = %d, want 0", n)
	}
}

func TestAppendEvent_TheLogIsAppendOnly(t *testing.T) {
	ctx := context.Background()
	db := migratedWorkspace(t)
	appendEvents(t, db, 1)

	const erasing = "SELECT set_config('meadowboard.erasing', 'on', true); "
	for _, stmt := range []string{
		"UPDATE events SET type = 'item.deleted'",
		"DELETE FROM events",
		"UPDATE events SET payload = '{}', erased_at = now()", // no declared erasure
		erasing + "UPDATE events SET payload = '{}'",          // not marked as erased
		erasing + "UPDATE events SET payload = '{}', erased_at = now(), occurred_at = now()",
		erasing + "UPDATE events SET payload = '{}', erased_at = now(), type = 'item.deleted'",
		erasing + "UPDATE events SET payload = '{}', erased_at = now(), visibility_scope = 'admins'",
		erasing + "DELETE FROM events",
		erasing + "TRUNCATE events CASCADE",
	} {
		if _, err := db.pool.Exec(ctx, "BEGIN; "+stmt+"; COMMIT"); err == nil {
			t.Errorf("%s succeeded, want events to be append-only", stmt)
		}
		_, _ = db.pool.Exec(ctx, "ROLLBACK")
	}
	if _, err := db.pool.Exec(ctx, "BEGIN; "+erasing+"UPDATE events SET payload = '{}', evidence = NULL, erased_at = now(); COMMIT"); err != nil {
		t.Errorf("an erasure failed: %v", err)
	}
}

func TestAppendEvent_SerialisesWritersSoSeqFollowsCommitOrder(t *testing.T) {
	ctx := context.Background()
	db := migratedWorkspace(t)

	firstAppended := make(chan struct{})
	releaseFirst := make(chan struct{})
	release := sync.OnceFunc(func() { close(releaseFirst) })
	defer release() // never leave the first transaction hanging if the test fails
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- db.InTx(ctx, func(tx *Tx) error {
			if _, err := tx.AppendEvent(ctx, testEvent(1)); err != nil {
				return err
			}
			close(firstAppended)
			<-releaseFirst
			return nil
		})
	}()
	<-firstAppended

	// While the first transaction is open, a second writer must wait.
	// Otherwise it could commit a higher seq first, and a consumer that
	// read it would skip the first event for good.
	waitCtx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	err := db.InTx(waitCtx, func(tx *Tx) error {
		_, err := tx.AppendEvent(waitCtx, testEvent(2))
		return err
	})
	if err == nil {
		t.Fatal("second writer appended while the first transaction was open; want it to wait")
	}

	release()
	if err := <-firstDone; err != nil {
		t.Fatalf("first transaction: %v", err)
	}
	appendEvents(t, db, 1)
}

func TestAppendEvent_ConcurrentWritersGetStrictlyIncreasingSeqs(t *testing.T) {
	ctx := context.Background()
	db := migratedWorkspace(t)

	const writers = 8
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- db.InTx(ctx, func(tx *Tx) error {
				_, err := tx.AppendEvent(ctx, testEvent(100+i))
				return err
			})
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("writer: %v", err)
		}
	}

	events, err := db.EventsAfter(ctx, 0, 100)
	if err != nil {
		t.Fatalf("EventsAfter: %v", err)
	}
	if len(events) != writers {
		t.Fatalf("events = %d, want %d", len(events), writers)
	}
	for i := 1; i < len(events); i++ {
		if events[i].Seq <= events[i-1].Seq {
			t.Fatalf("seq %d follows %d, want strictly increasing", events[i].Seq, events[i-1].Seq)
		}
	}
}

func TestEventsAfter_ResumesFromACursor(t *testing.T) {
	ctx := context.Background()
	db := migratedWorkspace(t)
	seqs := appendEvents(t, db, 5)

	page, err := db.EventsAfter(ctx, seqs[1], 2)
	if err != nil {
		t.Fatalf("EventsAfter: %v", err)
	}
	if len(page) != 2 || page[0].Seq != seqs[2] || page[1].Seq != seqs[3] {
		t.Fatalf("page = %+v, want seqs %d and %d", page, seqs[2], seqs[3])
	}
	rest, err := db.EventsAfter(ctx, seqs[4], 10)
	if err != nil || len(rest) != 0 {
		t.Fatalf("after the last event: %d events (err %v), want none", len(rest), err)
	}
}

func migratedWorkspace(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db := openTestDB(t)
	if _, err := db.Migrate(ctx, WorkspaceMigrations); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	for _, a := range []struct{ id, kind, account string }{
		{humanID, "human", "0193a5e0-0000-7000-8000-00000000b001"},
		{agentID, "agent", ""},
	} {
		var account any
		if a.account != "" {
			account = a.account
		}
		_, err := db.pool.Exec(ctx, `INSERT INTO actors (id, kind, account_id, display_name, status, created_at, updated_at)
			VALUES ($1, $2, $3, $2, 'active', $4, $4)`, a.id, a.kind, account, testTime)
		if err != nil {
			t.Fatalf("insert actor: %v", err)
		}
	}
	return db
}

func testEvent(n int, outbox ...string) NewEvent {
	return NewEvent{
		ID:            fmt.Sprintf("0193a5e0-0000-7000-8000-%012x", 0xe000+n),
		Type:          "item.updated",
		SchemaVersion: 1,
		ActorID:       agentID,
		OnBehalfOfID:  humanID,
		Subject:       Subject{Kind: "item", ID: itemID},
		Mutation:      &MutationRef{Name: "setStatus", ClientMutationID: fmt.Sprintf("0193a5e0-0000-7000-8000-%012x", 0xd000+n)},
		Payload:       json.RawMessage(`{"changes":{"title":{"from":"Docs","to":"Write the docs"}}}`),
		OccurredAt:    testTime.Add(time.Duration(n) * time.Second),
		Outbox:        outbox,
	}
}

func appendEvents(t *testing.T, db *DB, n int) []int64 {
	t.Helper()
	ctx := context.Background()
	var seqs []int64
	for i := range n {
		err := db.InTx(ctx, func(tx *Tx) error {
			seq, err := tx.AppendEvent(ctx, testEvent(1000+i))
			seqs = append(seqs, seq)
			return err
		})
		if err != nil {
			t.Fatalf("append event: %v", err)
		}
	}
	return seqs
}

func outboxTargets(t *testing.T, db *DB, seq int64) []string {
	t.Helper()
	rows, err := db.pool.Query(context.Background(), "SELECT target FROM outbox WHERE event_seq = $1 ORDER BY target", seq)
	if err != nil {
		t.Fatalf("read outbox: %v", err)
	}
	defer rows.Close()
	var targets []string
	for rows.Next() {
		var target string
		if err := rows.Scan(&target); err != nil {
			t.Fatalf("scan: %v", err)
		}
		targets = append(targets, target)
	}
	return targets
}

func countRows(t *testing.T, db *DB, table string) int {
	t.Helper()
	var n int
	if err := db.pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func assertJSONEqual(t *testing.T, got, want json.RawMessage) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("payload is not JSON: %v", err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("want is not JSON: %v", err)
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	if string(gb) != string(wb) {
		t.Fatalf("payload = %s, want %s", gb, wb)
	}
}

func TestAppendEvent_RecordsTheAutomation(t *testing.T) {
	ctx := context.Background()
	db := migratedWorkspace(t)
	const automation = "0193f000-0000-7000-8000-00000000a7a1"
	err := db.InTx(ctx, func(tx *Tx) error {
		e := testEvent(1)
		e.AutomationID = automation
		if _, err := tx.AppendEvent(ctx, e); err != nil {
			return err
		}
		_, err := tx.AppendEvent(ctx, testEvent(2))
		return err
	})
	if err != nil {
		t.Fatalf("InTx: %v", err)
	}
	events, err := db.EventsAfter(ctx, 0, 10)
	if err != nil || len(events) != 2 {
		t.Fatalf("EventsAfter = %d events, %v", len(events), err)
	}
	if events[0].AutomationID != automation || events[1].AutomationID != "" {
		t.Fatalf("automation ids = %q, %q; want %q and none", events[0].AutomationID, events[1].AutomationID, automation)
	}
}
