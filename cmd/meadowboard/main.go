// Command meadowboard is the Meadowboard server: the public API, the MCP
// server and the built web client in a single binary.
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/meadowboard/server/internal/push"
	"github.com/meadowboard/server/internal/secrets"
	"github.com/meadowboard/server/internal/webclient"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// Operator-facing command-line output. It is not shown to end users, so it
// is not part of the localised message catalogues.
const usage = `usage: meadowboard <command>

commands:
  serve       run the server (settings come from the environment;
              see specs/operations.md)
  migrate     migrate the control-plane and every workspace database,
              then exit; fails if any of them failed
  workspace   create a workspace with its first owner
              (meadowboard workspace create -h)
  sign-in-code
              print a one-time sign-in code for a member, for when
              no mail server is configured (meadowboard sign-in-code -h)
  secret-key  print a new secret key for MB_SECRET_KEY
  vapid-key   print a new VAPID private key for MB_VAPID_PRIVATE_KEY
  version     print the version and exit
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes the command in args and returns the process exit code.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "serve":
		return runServe(stderr)
	case "migrate":
		return runMigrate(stderr)
	case "workspace":
		return runWorkspace(args[1:], os.Getenv, stdout, stderr)
	case "sign-in-code":
		return runSignInCode(args[1:], os.Getenv, stdout, stderr)
	case "version":
		_, _ = fmt.Fprintf(stdout, "meadowboard %s\n", version)
		return 0
	case "secret-key":
		_, _ = fmt.Fprintln(stdout, secrets.NewKey())
		return 0
	case "vapid-key":
		key, err := push.NewPrivateKey()
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "generate a key: %v\n", err)
			return 1
		}
		_, _ = fmt.Fprintln(stdout, key)
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

func runMigrate(stderr io.Writer) int {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		slog.New(slog.NewJSONHandler(stderr, nil)).Error("invalid configuration", "err", err)
		return 2
	}
	log := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := migrateOnly(ctx, cfg.ControlPlaneURL, os.Getenv, log); err != nil {
		log.Error("migration failed", "err", err)
		return 1
	}
	return 0
}

func runServe(stderr io.Writer) int {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		slog.New(slog.NewJSONHandler(stderr, nil)).Error("invalid configuration", "err", err)
		return 2
	}
	cfg.WebClient = webclient.Embedded()
	log := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.ListenAddr)
	if err != nil {
		log.Error("listen", "addr", cfg.ListenAddr, "err", err)
		return 1
	}
	if err := serve(ctx, cfg, ln, os.Getenv, log); err != nil {
		log.Error("server stopped", "err", err)
		return 1
	}
	return 0
}
