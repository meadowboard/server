package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestPrune_DeletesOnlyWhatIsOlderThanTheCutoff(t *testing.T) {
	ctx := context.Background()
	db := migratedWorkspace(t)
	// One event per notification: a person gets one per event.
	var seqs []int64
	if err := db.InTx(ctx, func(tx *Tx) error {
		for n := range 5 {
			seq, err := tx.AppendEvent(ctx, testEvent(n+1))
			if err != nil {
				return err
			}
			seqs = append(seqs, seq)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cutoff := testTime.Add(-time.Hour)
	// More old rows than one batch, so pruning has to loop.
	old := pruneBatch + 3
	for i := range old + 2 {
		at := cutoff.Add(-time.Minute)
		if i >= old {
			at = cutoff.Add(time.Minute) // newer than the cutoff: kept
		}
		id := fmt.Sprintf("0193a5e0-0000-7000-8000-%012x", i)
		if _, err := db.pool.Exec(ctx, `INSERT INTO mutation_results (client_mutation_id, actor_id, name, version, status, http_status, created_at)
			VALUES ($1, $2, 'setStatus', 1, 'applied', 200, $3)`, id, humanID, at); err != nil {
			t.Fatal(err)
		}
		if i >= 3 && i < old {
			continue // a few old notifications are enough
		}
		seq := seqs[min(i, 3)+max(0, i-old)]
		if _, err := db.pool.Exec(ctx, `INSERT INTO notifications (id, recipient_actor_id, reason, event_seq, created_at)
			VALUES ($1, $2, 'mentioned', $3, $4)`, id, humanID, seq, at); err != nil {
			t.Fatal(err)
		}
	}

	res, err := db.Prune(ctx, cutoff, cutoff)
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if res.MutationResults != int64(old) || res.Notifications != 3 {
		t.Fatalf("pruned %+v, want %d mutation results and 3 notifications", res, old)
	}
	for _, table := range []string{"mutation_results", "notifications"} {
		var left int
		if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE created_at > $1`, cutoff).Scan(&left); err != nil || left != 2 {
			t.Fatalf("%s left = %d (err %v), want the 2 newer rows", table, left, err)
		}
	}
	if res, err := db.Prune(ctx, cutoff, cutoff); err != nil || res != (PruneResult{}) {
		t.Fatalf("second Prune = %+v, %v; want nothing", res, err)
	}
}
