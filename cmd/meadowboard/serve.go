package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/api"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/system"
	"github.com/meadowboard/server/internal/tenancy"
	"github.com/meadowboard/server/locales"
)

const shutdownTimeout = 20 * time.Second

// serve runs the server on ln until ctx is cancelled, then shuts down
// gracefully.
func serve(ctx context.Context, cfg config, ln net.Listener, getenv func(string) string, log *slog.Logger) error {
	controlPlane, err := store.Open(ctx, cfg.ControlPlaneURL)
	if err != nil {
		return fmt.Errorf("open control-plane database: %w", err)
	}
	defer controlPlane.Close()

	if cfg.MigrateOnStart {
		if err := migrate(ctx, controlPlane, getenv, log); err != nil {
			return err
		}
	}

	catalog, err := locales.Load()
	if err != nil {
		return err
	}
	pools := &tenancy.Pools{ResolveDSN: tenancy.EnvDSNResolver{Getenv: getenv}.Resolve}
	defer pools.Close()

	mux := http.NewServeMux()
	api.HealthHandlers(mux, controlPlane)
	publicAPI := api.New(api.Options{
		Messages:       catalog,
		Routing:        api.WorkspaceRouting{BaseDomain: cfg.BaseDomain, DefaultSlug: cfg.DefaultWorkspace},
		Directory:      controlPlane,
		Pools:          pools,
		Log:            log,
		Clock:          system.Clock{},
		IDs:            system.UUIDv7{},
		Limits:         cfg.RateLimits,
		TrustedProxies: cfg.TrustedProxies,
		ReplayWindow:   time.Duration(cfg.ReplayDays) * 24 * time.Hour,
	})
	mux.Handle("/v1/", publicAPI)
	mux.Handle("/oauth/", publicAPI)

	route := func(r *http.Request) string {
		_, pattern := mux.Handler(r)
		if pattern == "/v1/" || pattern == "/oauth/" {
			return publicAPI.Route(r)
		}
		return api.RoutePattern(pattern)
	}
	srv := &http.Server{
		Handler:           api.Observe(mux, system.UUIDv7{}, system.Clock{}, log, route),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	log.Info("serving", "addr", ln.Addr().String())

	select {
	case err := <-errc:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shut down: %w", err)
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("http server: %w", err)
	}
	return nil
}

// migrate brings the control plane and every workspace to the current
// schema. A failing control plane stops the server. Failing workspaces are
// logged and the server starts anyway, so one broken workspace doesn't take
// every other workspace down.
func migrate(ctx context.Context, controlPlane *store.DB, getenv func(string) string, log *slog.Logger) error {
	m := &tenancy.Migrator{
		ControlPlane:           controlPlane,
		ControlPlaneMigrations: store.ControlPlaneMigrations,
		Workspaces: tenancy.ControlPlaneWorkspaces{
			Routes:     controlPlane,
			ResolveDSN: tenancy.EnvDSNResolver{Getenv: getenv}.Resolve,
		},
		WorkspaceMigrations: store.WorkspaceMigrations,
	}
	report, err := m.Run(ctx)
	if len(report.ControlPlane) > 0 {
		log.Info("migrated control plane", "applied", report.ControlPlane)
	}
	for _, w := range report.Workspaces {
		switch {
		case w.Err != nil:
			log.Error("workspace migration failed", "workspace", w.ID, "err", w.Err)
		case len(w.Applied) > 0:
			log.Info("migrated workspace", "workspace", w.ID, "applied", w.Applied)
		}
	}
	var failed *tenancy.WorkspacesFailedError
	if err != nil && !errors.As(err, &failed) {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}
