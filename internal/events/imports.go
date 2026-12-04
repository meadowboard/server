package events

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/importer"
	"github.com/meadowboard/server/internal/store"
)

// Import settings (specs/export.md).
const (
	importLease    = 30 * time.Minute
	importAttempts = 3
)

// ImportRunner works through unfinished imports.
type ImportRunner struct {
	Routes Routes
	Pools  Pools
	IDs    domain.IDGenerator
	Now    func() time.Time
	Log    *slog.Logger
}

// Run works now and then once per interval, until ctx ends.
func (b *ImportRunner) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := b.Work(ctx); err != nil && ctx.Err() == nil {
			b.Log.Error("importing failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Work processes every unfinished import once. A workspace that fails is
// logged, and the others are still processed.
func (b *ImportRunner) Work(ctx context.Context) error {
	routes, err := b.Routes.ListMigratableWorkspaces(ctx)
	if err != nil {
		return err
	}
	for _, r := range routes {
		db, err := b.Pools.Get(ctx, r.ID, r.DSNRef)
		if err == nil {
			err = b.WorkWorkspace(ctx, db)
		}
		if err != nil && ctx.Err() == nil {
			b.Log.Error("importing failed", "workspace", r.Slug, "error", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// WorkWorkspace processes the unfinished imports of one workspace.
func (b *ImportRunner) WorkWorkspace(ctx context.Context, db *store.DB) error {
	runner := &importer.Runner{DB: db, NewID: func() string { return b.IDs.NewID().String() }, Now: b.Now}
	for {
		job, err := db.ClaimImport(ctx, b.Now(), importLease)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if job.Attempts > importAttempts {
			if err := runner.Fail(ctx, job); err != nil {
				return err
			}
			continue
		}
		if err := runner.Process(ctx, job); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// The lease runs out and the import is tried again, from the
			// first project not yet written.
			b.Log.Warn("an import failed", "import", job.ID, "attempt", job.Attempts, "error", err)
			return nil
		}
	}
}
