// Package reminders writes due-date reminders (specs/notifications.md,
// Due dates): once a workspace's day reaches the reminder hour, every open
// item due tomorrow gets item.due_soon and every open item due yesterday
// gets item.overdue, each once, with their notifications.
package reminders

import (
	"context"
	"log/slog"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/mutate"
	"github.com/meadowboard/server/internal/store"
)

// Routes lists the workspaces to remind. *store.DB (control plane)
// implements it.
type Routes interface {
	ListMigratableWorkspaces(ctx context.Context) ([]store.WorkspaceRoute, error)
}

// Pools opens workspace databases. *tenancy.Pools implements it.
type Pools interface {
	Get(ctx context.Context, workspaceID, dsnRef string) (*store.DB, error)
}

const batchSize = 100

// Writer writes the reminders of every workspace.
type Writer struct {
	Routes Routes
	Pools  Pools
	// Executor returns a workspace's mutation executor, which writes each
	// reminder with its notifications.
	Executor func(workspaceID string, db *store.DB) (mutate.Executor, error)
	Now      func() time.Time
	Log      *slog.Logger
}

// Run writes due reminders every interval until ctx is done.
func (w *Writer) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := w.RunOnce(ctx); err != nil && ctx.Err() == nil {
			w.Log.Error("due-date reminders failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// RunOnce writes the due reminders of every workspace, once. A workspace
// that fails is logged, and the others still run.
func (w *Writer) RunOnce(ctx context.Context) error {
	routes, err := w.Routes.ListMigratableWorkspaces(ctx)
	if err != nil {
		return err
	}
	for _, route := range routes {
		db, err := w.Pools.Get(ctx, route.ID, route.DSNRef)
		if err == nil {
			err = w.RunWorkspace(ctx, route.ID, db)
		}
		if err != nil && ctx.Err() == nil {
			w.Log.Error("due-date reminders failed", "workspace", route.Slug, "error", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// RunWorkspace writes the due reminders of one workspace.
func (w *Writer) RunWorkspace(ctx context.Context, workspaceID string, db *store.DB) error {
	settings, err := db.Settings(ctx)
	if err != nil {
		return err
	}
	loc, err := time.LoadLocation(settings.Timezone)
	if err != nil {
		loc = time.UTC
	}
	dueSoon, overdue, ok := domain.ReminderDays(w.Now(), loc)
	if !ok {
		return nil
	}
	ex, err := w.Executor(workspaceID, db)
	if err != nil {
		return err
	}
	for _, r := range []struct {
		kind  string
		dueOn time.Time
	}{{store.DueSoon, dueSoon}, {store.Overdue, overdue}} {
		if err := remind(ctx, &ex, db, r.kind, r.dueOn); err != nil {
			return err
		}
	}
	return nil
}

// remind writes the reminders of kind for the items due on dueOn, in
// batches, until none is left or a batch writes nothing.
func remind(ctx context.Context, ex *mutate.Executor, db *store.DB, kind string, dueOn time.Time) error {
	for {
		items, err := db.ItemsDueForReminder(ctx, kind, dueOn, batchSize)
		if err != nil {
			return err
		}
		wrote := false
		for _, it := range items {
			ok, err := ex.Remind(ctx, it.ItemID, kind, dueOn)
			if err != nil {
				return err
			}
			wrote = wrote || ok
		}
		if len(items) < batchSize || !wrote {
			return nil
		}
	}
}
