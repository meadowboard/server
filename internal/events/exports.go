package events

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/export"
	"github.com/meadowboard/server/internal/store"
)

// Export settings (specs/export.md).
const (
	exportLease    = 10 * time.Minute
	exportAttempts = 3
	// ExportFileLifetime is how long a ready export's file is kept.
	ExportFileLifetime = 7 * 24 * time.Hour
)

// ExportBuilder builds the documents of running exports.
type ExportBuilder struct {
	Routes        Routes
	Pools         Pools
	IDs           domain.IDGenerator
	ServerVersion string
	Now           func() time.Time
	Log           *slog.Logger
}

// Build builds every running export once. A workspace that fails is
// logged, and the others are still built.
func (b *ExportBuilder) Build(ctx context.Context) error {
	routes, err := b.Routes.ListMigratableWorkspaces(ctx)
	if err != nil {
		return err
	}
	for _, r := range routes {
		db, err := b.Pools.Get(ctx, r.ID, r.DSNRef)
		if err == nil {
			err = b.BuildWorkspace(ctx, r.ID, db)
		}
		if err != nil && ctx.Err() == nil {
			b.Log.Error("building exports failed", "workspace", r.Slug, "error", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// Run builds now and then once per interval, until ctx ends.
func (b *ExportBuilder) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := b.Build(ctx); err != nil && ctx.Err() == nil {
			b.Log.Error("building exports failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// BuildWorkspace builds the running exports of one workspace.
func (b *ExportBuilder) BuildWorkspace(ctx context.Context, workspaceID string, db *store.DB) error {
	for {
		job, err := db.ClaimExport(ctx, b.Now(), exportLease)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if job.Attempts > exportAttempts {
			if err := db.FailExport(ctx, job.ID); err != nil {
				return err
			}
			continue
		}
		err = b.build(ctx, workspaceID, db, job)
		for retry := 1; errors.Is(err, store.ErrExportOutdated) && retry < exportAttempts; retry++ {
			err = b.build(ctx, workspaceID, db, job)
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// The lease runs out and the export is tried again.
			b.Log.Warn("building an export failed", "export", job.ID, "attempt", job.Attempts, "error", err)
			return nil
		}
	}
}

func (b *ExportBuilder) build(ctx context.Context, workspaceID string, db *store.DB, job store.ExportJob) error {
	now := b.Now()
	gz, doc, err := export.Build(ctx, db, workspaceID, b.ServerVersion, job, now)
	if err != nil {
		return err
	}
	counts := doc.Counts()
	return db.InTx(ctx, func(tx *store.Tx) error {
		if err := tx.FinishExport(ctx, job.ID, doc.Seq, counts, gz, now, now.Add(ExportFileLifetime)); err != nil {
			return err
		}
		payload, err := json.Marshal(struct {
			Seq    int64          `json:"seq"`
			Counts map[string]int `json:"counts"`
		}{doc.Seq, counts})
		if err != nil {
			return err
		}
		_, err = tx.AppendEvent(ctx, store.NewEvent{ID: b.IDs.NewID().String(), Type: "export.ready", SchemaVersion: 1,
			ActorID: job.ActorID, OnBehalfOfID: job.OnBehalfOfID, Subject: store.Subject{Kind: "export", ID: job.ID}, Payload: payload, OccurredAt: now})
		return err
	})
}
