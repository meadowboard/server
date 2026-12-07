package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/meadowboard/server/internal/events"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/system"
	"github.com/meadowboard/server/internal/tenancy"
)

// Operator-facing command-line output, like usage in main.go.
const workspaceUsage = `usage: meadowboard workspace create --slug <slug> --db <env:VARIABLE> --owner <email> [flags]

Adds a workspace to the control plane, migrates its database and makes
the owner its first member, with the owner role. The owner signs in with
an email code (MB_SMTP_URL) or an OIDC provider (MB_OIDC_PROVIDERS).
Without a mail server, ` + "`meadowboard sign-in-code`" + ` prints a code instead.

flags:
`

// runWorkspace runs `meadowboard workspace <subcommand>`.
func runWorkspace(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "create" {
		_, _ = fmt.Fprint(stderr, workspaceUsage)
		return 2
	}
	fs := flag.NewFlagSet("workspace create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, workspaceUsage)
		fs.PrintDefaults()
	}
	var w tenancy.NewWorkspace
	fs.StringVar(&w.Slug, "slug", "", "the workspace's slug: its host name label under MB_BASE_DOMAIN, and the value for MB_DEFAULT_WORKSPACE")
	fs.StringVar(&w.Name, "name", "", "the operator's label for the workspace (default: the slug)")
	fs.StringVar(&w.DSNRef, "db", "", "where the workspace database's connection string comes from: env:<VARIABLE>")
	fs.StringVar(&w.OwnerEmail, "owner", "", "email address of the first owner")
	fs.StringVar(&w.Locale, "locale", "en", "language of the owner's account, if it is new")
	fs.BoolVar(&w.IfMissing, "if-missing", false, "succeed when the workspace exists with the same database, and only make sure the owner is a member")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if err := w.Validate(); err != nil {
		_, _ = fmt.Fprintf(stderr, "%v\n", err)
		return 2
	}
	cfg, err := loadConfig(getenv)
	if err != nil {
		slog.New(slog.NewJSONHandler(stderr, nil)).Error("invalid configuration", "err", err)
		return 2
	}
	log := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	created, err := createWorkspace(ctx, cfg.ControlPlaneURL, w, getenv, log)
	switch {
	case errors.Is(err, tenancy.ErrWorkspaceExists):
		_, _ = fmt.Fprintf(stderr, "workspace %q exists; use --if-missing to only add the owner\n", w.Slug)
		return 1
	case err != nil:
		log.Error("create workspace", "workspace", w.Slug, "err", err)
		return 1
	}
	what := "created workspace"
	if created.Existed {
		what = "workspace exists"
	}
	owner := "added its owner"
	if created.OwnerExisted {
		owner = "its owner is a member already"
	}
	_, _ = fmt.Fprintf(stdout, "%s %s (%s); %s\n", what, w.Slug, created.ID, owner)
	return 0
}

// createWorkspace creates a workspace with its first owner.
func createWorkspace(ctx context.Context, controlPlaneURL string, w tenancy.NewWorkspace, getenv func(string) string,
	log *slog.Logger) (tenancy.Created, error) {
	controlPlane, err := store.Open(ctx, controlPlaneURL)
	if err != nil {
		return tenancy.Created{}, fmt.Errorf("open control-plane database: %w", err)
	}
	defer controlPlane.Close()
	ids, clock := system.UUIDv7{}, system.Clock{}
	c := &tenancy.Creator{
		ControlPlane: controlPlane,
		ResolveDSN:   tenancy.EnvDSNResolver{Getenv: getenv}.Resolve,
		Open:         store.Open,
		Migrate: func(ctx context.Context) error {
			if err := runMigrations(ctx, controlPlane, getenv, log); err != nil {
				return fmt.Errorf("migrate: %w", err)
			}
			return nil
		},
		ApplyMemberChanges: func(ctx context.Context, db *store.DB, workspaceID string, now time.Time) error {
			return events.ApplyMemberChanges(ctx, db, controlPlane, workspaceID, now)
		},
		NewID: ids.NewID,
		Now:   clock.Now,
	}
	return c.Create(ctx, w)
}
