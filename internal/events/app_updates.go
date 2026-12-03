package events

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/meadowboard/server/internal/apps"
	"github.com/meadowboard/server/internal/store"
)

// AppRefresher fetches every installed app's manifest again and applies
// what changed (specs/apps.md, Updating). The app itself is the actor of
// the changes it records.
type AppRefresher struct {
	Routes  Routes
	Pools   Pools
	Updater *apps.Updater
	Log     *slog.Logger
}

// Refresh refreshes every app of every workspace once. A workspace or app
// that fails is logged, and the others are still refreshed.
func (d *AppRefresher) Refresh(ctx context.Context) error {
	routes, err := d.Routes.ListMigratableWorkspaces(ctx)
	if err != nil {
		return err
	}
	for _, r := range routes {
		db, err := d.Pools.Get(ctx, r.ID, r.DSNRef)
		if err == nil {
			err = d.RefreshWorkspace(ctx, db)
		}
		if err != nil && ctx.Err() == nil {
			d.Log.Error("refreshing app manifests failed", "workspace", r.Slug, "error", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// RefreshWorkspace refreshes the apps installed in one workspace.
func (d *AppRefresher) RefreshWorkspace(ctx context.Context, db *store.DB) error {
	installed, err := db.ListInstalledApps(ctx)
	if err != nil {
		return err
	}
	for _, app := range installed {
		err := d.Updater.Update(ctx, db, app.ActorID, apps.Actor{ID: app.ActorID, OnBehalfOfID: app.ActorID}, nil)
		var problem *apps.Problem
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.As(err, &problem):
			d.Log.Info("app manifest not applied", "app", app.AppKey, "reason", problem.ReasonKey)
		case err != nil && !errors.Is(err, store.ErrNotFound):
			d.Log.Warn("refreshing an app manifest failed", "app", app.AppKey, "error", err)
		}
	}
	return nil
}

// Run refreshes now and then once per interval, until ctx ends.
func (d *AppRefresher) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := d.Refresh(ctx); err != nil && ctx.Err() == nil {
			d.Log.Error("refreshing app manifests failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
