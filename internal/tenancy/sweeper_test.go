package tenancy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/store/storetest"
)

type staticRoutes []store.WorkspaceRoute

// challengeSweep records the cutoff it was asked to delete before.
type challengeSweep struct{ before time.Time }

func (c *challengeSweep) DeleteExpiredAuthChallenges(_ context.Context, before time.Time) (int64, error) {
	c.before = before
	return 0, nil
}

func TestSweeper_ControlPlane(t *testing.T) {
	now := time.Date(2027, 6, 1, 12, 0, 0, 0, time.UTC)
	cp := &challengeSweep{}
	s := &Sweeper{Routes: staticRoutes{}, ControlPlane: cp, Now: func() time.Time { return now }, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if _, err := s.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !cp.before.Equal(now.Add(-AuthChallengeRetention)) {
		t.Fatalf("challenges deleted before %v, want a day ago", cp.before)
	}
}

func (s staticRoutes) ListMigratableWorkspaces(context.Context) ([]store.WorkspaceRoute, error) {
	return s, nil
}

// TestSweeper_KeepsGoingWhenOneWorkspaceFails sweeps two working
// workspaces around one whose database can't be opened.
func TestSweeper_KeepsGoingWhenOneWorkspaceFails(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2027, 6, 1, 12, 0, 0, 0, time.UTC)
	dsns := map[string]string{"ref-a": storetest.NewDatabase(t), "ref-c": storetest.NewDatabase(t)}
	pools := &Pools{ResolveDSN: func(_ context.Context, ref string) (string, error) {
		if dsn, ok := dsns[ref]; ok {
			return dsn, nil
		}
		return "", errors.New("no such secret")
	}}
	t.Cleanup(pools.Close)
	for _, id := range []string{"ws-a", "ws-c"} {
		db, err := pools.Get(ctx, id, "ref-"+id[3:])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Migrate(ctx, store.WorkspaceMigrations); err != nil {
			t.Fatal(err)
		}
		if err := db.InTx(ctx, func(tx *store.Tx) error {
			return tx.InsertActor(ctx, store.Actor{ID: "0193a5e0-0000-7000-8000-00000000a001", Kind: "agent", DisplayName: "Bot", Status: "active"}, now)
		}); err != nil {
			t.Fatal(err)
		}
		// One result older than the retention, one younger.
		for i, age := range []time.Duration{MutationResultRetention + time.Hour, time.Hour} {
			if err := db.InTx(ctx, func(tx *store.Tx) error {
				return tx.InsertMutationResult(ctx, store.MutationResult{
					ClientMutationID: fmt.Sprintf("0193a5e0-0000-7000-8000-00000000c%03d", i), ActorID: "0193a5e0-0000-7000-8000-00000000a001",
					Name: "setStatus", Version: 1, Status: "applied", HTTPStatus: 200, CreatedAt: now.Add(-age),
				})
			}); err != nil {
				t.Fatal(err)
			}
		}
	}

	s := &Sweeper{
		Routes: staticRoutes{{ID: "ws-a", Slug: "a", DSNRef: "ref-a"}, {ID: "ws-b", Slug: "b", DSNRef: "ref-b"}, {ID: "ws-c", Slug: "c", DSNRef: "ref-c"}},
		Pools:  pools,
		Now:    func() time.Time { return now },
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	results, err := s.Sweep(ctx)
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if len(results) != 3 || results[1].Err == nil {
		t.Fatalf("results = %+v, want ws-b to fail", results)
	}
	for _, i := range []int{0, 2} {
		if r := results[i]; r.Err != nil || r.Pruned.MutationResults != 1 {
			t.Fatalf("%s = %+v, want one result pruned", r.ID, r)
		}
	}
}
