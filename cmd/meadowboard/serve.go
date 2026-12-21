package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	server "github.com/meadowboard/server"
	"github.com/meadowboard/server/internal/api"
	"github.com/meadowboard/server/internal/appmanifest"
	"github.com/meadowboard/server/internal/apps"
	"github.com/meadowboard/server/internal/automation"
	"github.com/meadowboard/server/internal/events"
	"github.com/meadowboard/server/internal/mail"
	"github.com/meadowboard/server/internal/mcp"
	"github.com/meadowboard/server/internal/metrics"
	"github.com/meadowboard/server/internal/models"
	"github.com/meadowboard/server/internal/push"
	"github.com/meadowboard/server/internal/reminders"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/system"
	"github.com/meadowboard/server/internal/tenancy"
	"github.com/meadowboard/server/internal/webclient"
	"github.com/meadowboard/server/internal/webhooks"
	"github.com/meadowboard/server/locales"
)

const shutdownTimeout = 20 * time.Second

// sweepInterval is how often expired data is deleted (specs/operations.md,
// Retention).
const sweepInterval = time.Hour

// pushInterval is how often the outbox is checked for pushes to send.
const pushInterval = 5 * time.Second

// invitationEmailInterval is how often the outbox is checked for
// invitation emails to send.
const invitationEmailInterval = 10 * time.Second

// notificationEmailInterval is how often unread notifications are checked
// for email (specs/notifications.md, Email delivery).
const notificationEmailInterval = time.Minute

// webhookInterval is how often the outbox is checked for webhooks to
// deliver.
const webhookInterval = 2 * time.Second

// automationInterval is how often the outbox is checked for automation
// runs that are due.
const automationInterval = 2 * time.Second

// appRefreshInterval is how often installed apps' manifests are fetched
// again (specs/apps.md, Updating).
const appRefreshInterval = 24 * time.Hour

// exportInterval is how often running exports are looked for.
const exportInterval = 3 * time.Second

// importInterval is how often unfinished imports are looked for.
const importInterval = 3 * time.Second

// embedInterval is how often items are checked for embeddings to compute.
const embedInterval = 30 * time.Second

// reminderInterval is how often due-date reminders are looked for.
const reminderInterval = time.Minute

// memberChangeInterval is how often membership changes that were
// committed but not applied to the control plane are retried.
const memberChangeInterval = 30 * time.Second

// saveOIDCProviders records the configured OIDC providers in the control
// plane, which keeps their ids stable for the accounts linked to them.
func saveOIDCProviders(ctx context.Context, cp *store.DB, list []oidcProviderConfig) ([]api.OIDCProvider, error) {
	out := make([]api.OIDCProvider, 0, len(list))
	ids := system.UUIDv7{}
	for _, p := range list {
		id, err := cp.UpsertDeploymentOIDCProvider(ctx, store.OIDCProvider{ID: ids.NewID().String(), Name: p.Name, Issuer: p.Issuer,
			ClientID: p.ClientID}, time.Now())
		if err != nil {
			return nil, err
		}
		out = append(out, api.OIDCProvider{ID: id, Name: p.Name, Issuer: p.Issuer, ClientID: p.ClientID, ClientSecret: p.ClientSecret})
	}
	return out, nil
}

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
	pools := &tenancy.Pools{
		ResolveDSN: tenancy.EnvDSNResolver{Getenv: getenv}.Resolve,
		// A workspace whose migration failed, or that was never migrated,
		// answers 503 instead of running on a schema this release doesn't
		// expect (specs/operations.md).
		Check: func(ctx context.Context, db *store.DB) error { return db.CheckSchema(ctx, store.WorkspaceMigrations) },
	}
	defer pools.Close()

	mux := http.NewServeMux()
	api.HealthHandlers(mux, controlPlane)
	reg := metrics.NewRegistry()
	reg.RegisterRuntime()
	apiMetrics := api.NewMetrics(reg, version)
	oidcProviders, err := saveOIDCProviders(ctx, controlPlane, cfg.OIDCProviders)
	if err != nil {
		return err
	}
	var mailer mail.Sender
	if cfg.Mailer != nil {
		mailer = cfg.Mailer
	}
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
		Metrics:        apiMetrics,
		VAPID:          cfg.VAPID,
		SecretKey:      cfg.SecretKey,
		Accounts:       controlPlane,
		Mailer:         mailer,
		EmailText:      catalog,
		ModelProviders: cfg.ModelProviders,
		OIDCProviders:  oidcProviders,
		OIDCAllowHTTP:  cfg.OIDCAllowHTTP,
		AppManifests:   &appmanifest.Fetcher{TrustedHosts: cfg.TrustedAppHosts},
		AppCalls:       &webhooks.Sender{TrustedHosts: cfg.TrustedAppHosts},
		// Invitations are emailed only when there is a mail server and
		// the workspaces' URLs are known for the link.
		InvitationEmails: mailer != nil && (cfg.BaseDomain != "" || cfg.PublicURL != nil),
	})
	mux.Handle("/v1/", publicAPI)
	mux.Handle("/oauth/", publicAPI)
	mux.Handle("/.well-known/oauth-authorization-server", publicAPI)
	mux.Handle("/.well-known/oauth-protected-resource/", publicAPI)
	mcpServer, err := mcp.New(publicAPI, server.OpenAPI, buildVersion())
	if err != nil {
		return err
	}
	mux.Handle("/mcp", mcpServer)
	publicAPI.SetMCP(mcpServer)
	// Every other path belongs to the web client (specs/operations.md,
	// Web client).
	if cfg.WebClient != nil {
		mux.Handle("/", webclient.Handler(cfg.WebClient))
	} else {
		log.Info("built without the web client; serving the API only")
	}

	route := func(r *http.Request) string {
		_, pattern := mux.Handler(r)
		if pattern == "/v1/" || pattern == "/oauth/" || strings.HasPrefix(pattern, "/.well-known/") {
			return publicAPI.Route(r)
		}
		return api.RoutePattern(pattern)
	}
	srv := &http.Server{
		Handler:           api.Observe(mux, system.UUIDv7{}, system.Clock{}, log, apiMetrics, route),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}

	sweeper := &tenancy.Sweeper{Routes: controlPlane, ControlPlane: controlPlane, Pools: pools, Now: system.Clock{}.Now, Log: log}
	sweepCtx, stopSweeping := context.WithCancel(ctx)
	defer stopSweeping()
	go sweeper.Run(sweepCtx, sweepInterval)
	// Membership changes committed before the server last stopped take
	// effect before any request is served (specs/members.md).
	memberChanges := &events.MemberChangeDeliverer{Routes: controlPlane, Pools: pools, Directory: controlPlane, Now: system.Clock{}.Now, Log: log}
	memberChanges.Deliver(ctx)
	go memberChanges.Run(sweepCtx, memberChangeInterval)
	if cfg.VAPID != nil {
		deliverer := &events.PushDeliverer{Routes: controlPlane, Pools: pools, Members: controlPlane, Messages: catalog,
			Sender: &push.Sender{VAPID: cfg.VAPID, Now: system.Clock{}.Now}, Now: system.Clock{}.Now, Log: log}
		go deliverer.Run(sweepCtx, pushInterval)
	}

	webhookDeliverer := &events.WebhookDeliverer{Routes: controlPlane, Pools: pools, Key: cfg.SecretKey, Sender: &webhooks.Sender{TrustedHosts: cfg.TrustedAppHosts},
		IDs: system.UUIDv7{}, Now: system.Clock{}.Now, Log: log}
	go webhookDeliverer.Run(sweepCtx, webhookInterval)

	automationRunner := &automation.Runner{Routes: controlPlane, Pools: pools, Executor: publicAPI.Executor, IDs: system.UUIDv7{},
		Now: system.Clock{}.Now, Log: log, Metrics: automation.NewMetrics(reg)}
	go automationRunner.Run(sweepCtx, automationInterval)

	dueReminders := &reminders.Writer{Routes: controlPlane, Pools: pools, Executor: publicAPI.Executor, Now: system.Clock{}.Now, Log: log}
	go dueReminders.Run(sweepCtx, reminderInterval)

	appRefresher := &events.AppRefresher{Routes: controlPlane, Pools: pools, Log: log,
		Updater: &apps.Updater{Fetcher: &appmanifest.Fetcher{TrustedHosts: cfg.TrustedAppHosts}, IDs: system.UUIDv7{}, Now: system.Clock{}.Now}}
	go appRefresher.Run(sweepCtx, appRefreshInterval)

	exports := &events.ExportBuilder{Routes: controlPlane, Pools: pools, IDs: system.UUIDv7{}, ServerVersion: version,
		Now: system.Clock{}.Now, Log: log}
	go exports.Run(sweepCtx, exportInterval)

	imports := &events.ImportRunner{Routes: controlPlane, Pools: pools, IDs: system.UUIDv7{}, Now: system.Clock{}.Now, Log: log}
	go imports.Run(sweepCtx, importInterval)

	embedder := &events.ItemEmbedder{Routes: controlPlane, Pools: pools, Key: cfg.SecretKey, Embedder: &models.Client{},
		Now: system.Clock{}.Now, Log: log}
	go embedder.Run(sweepCtx, embedInterval)

	if mailer != nil {
		invitations := &events.InvitationMailer{Routes: controlPlane, Pools: pools, Members: controlPlane, Text: catalog,
			Mailer: mailer, WorkspaceURL: cfg.workspaceURL, Now: system.Clock{}.Now, Log: log}
		go invitations.Run(sweepCtx, invitationEmailInterval)
		if cfg.BaseDomain != "" || cfg.PublicURL != nil {
			notificationEmails := &events.NotificationMailer{Routes: controlPlane, Pools: pools, Members: controlPlane,
				Accounts: controlPlane, Text: catalog, Mailer: mailer, WorkspaceURL: cfg.workspaceURL, Now: system.Clock{}.Now, Log: log}
			go notificationEmails.Run(sweepCtx, notificationEmailInterval)
		}
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	log.Info("serving", "addr", ln.Addr().String())

	if cfg.MetricsAddr != "" {
		metricsSrv, err := serveMetrics(ctx, cfg.MetricsAddr, reg, log)
		if err != nil {
			_ = srv.Close()
			return err
		}
		defer func() { _ = metricsSrv.Close() }()
	}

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
// schema before serving. A failing control plane stops the server. Failing
// workspaces are logged and the server starts anyway, so one broken
// workspace doesn't take every other workspace down.
func migrate(ctx context.Context, controlPlane *store.DB, getenv func(string) string, log *slog.Logger) error {
	err := runMigrations(ctx, controlPlane, getenv, log)
	var failed *tenancy.WorkspacesFailedError
	if err != nil && !errors.As(err, &failed) {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

// migrateOnly is the migrate command: it migrates the control plane and
// every workspace, and fails if any of them failed.
func migrateOnly(ctx context.Context, controlPlaneURL string, getenv func(string) string, log *slog.Logger) error {
	controlPlane, err := store.Open(ctx, controlPlaneURL)
	if err != nil {
		return fmt.Errorf("open control-plane database: %w", err)
	}
	defer controlPlane.Close()
	if err := runMigrations(ctx, controlPlane, getenv, log); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

// runMigrations runs the migrator and logs what it did. It returns a
// *tenancy.WorkspacesFailedError when only workspaces failed.
func runMigrations(ctx context.Context, controlPlane *store.DB, getenv func(string) string, log *slog.Logger) error {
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
	return err
}

// serveMetrics serves GET /metrics on its own listener at addr, never on
// the public one (specs/operations.md, Metrics).
func serveMetrics(ctx context.Context, addr string, reg *metrics.Registry, log *slog.Logger) (*http.Server, error) {
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("metrics listener: %w", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", metrics.ContentType)
		if err := reg.WriteText(w); err != nil {
			log.Warn("write metrics", "err", err)
		}
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelWarn)}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("metrics server", "err", err)
		}
	}()
	log.Info("serving metrics", "addr", ln.Addr().String())
	return srv, nil
}

// buildVersion is the module version the binary was built from, or
// "devel" for a local build.
func buildVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "devel"
}
