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

	"github.com/meadowboard/server/internal/auth"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/system"
)

// Operator-facing command-line output, like usage in main.go.
const signInCodeUsage = `usage: meadowboard sign-in-code --workspace <slug> --email <email>

Creates a sign-in code for a member of a workspace and prints it instead
of emailing it, for when no mail server is configured (MB_SMTP_URL). The
member enters their email address on the workspace's sign-in page and
then this code. It works once, on that workspace only, for 10 minutes,
and it replaces the member's earlier unused codes.

flags:
`

// runSignInCode runs `meadowboard sign-in-code`.
func runSignInCode(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sign-in-code", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, signInCodeUsage)
		fs.PrintDefaults()
	}
	slug := fs.String("workspace", "", "the workspace's slug")
	email := fs.String("email", "", "email address of a member of the workspace")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if *slug == "" || *email == "" {
		fs.Usage()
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
	cp, err := store.Open(ctx, cfg.ControlPlaneURL)
	if err != nil {
		log.Error("open control-plane database", "err", err)
		return 1
	}
	defer cp.Close()
	now := system.Clock{}.Now()
	issued, err := auth.IssueSignInCode(ctx, cp, *slug, *email, system.UUIDv7{}.NewID().String(), now)
	switch {
	case errors.Is(err, store.ErrNotFound):
		_, _ = fmt.Fprintf(stderr, "no active workspace %q\n", *slug)
		return 1
	case errors.Is(err, auth.ErrNotAMember):
		_, _ = fmt.Fprintf(stderr, "%s is not a member of workspace %q\n", *email, *slug)
		return 1
	case err != nil:
		log.Error("create sign-in code", "workspace", *slug, "err", err)
		return 1
	}
	// The code itself goes to stdout only, never to the log.
	log.Info("created a sign-in code", "workspace", *slug, "expires_at", issued.ExpiresAt)
	_, _ = fmt.Fprintf(stdout, "%s\n", issued.Code)
	_, _ = fmt.Fprintf(stderr, "Sign-in code for %s on workspace %s. It works once, until %s.\n",
		issued.Email, *slug, issued.ExpiresAt.Format("15:04:05 MST"))
	return 0
}
