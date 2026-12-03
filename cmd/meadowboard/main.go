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
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// Operator-facing command-line output. It is not shown to end users, so it
// is not part of the localised message catalogues.
const usage = `usage: meadowboard <command>

commands:
  serve     run the server (settings come from the environment;
            see specs/operations.md)
  version   print the version and exit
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
	case "version":
		_, _ = fmt.Fprintf(stdout, "meadowboard %s\n", version)
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

func runServe(stderr io.Writer) int {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		slog.New(slog.NewJSONHandler(stderr, nil)).Error("invalid configuration", "err", err)
		return 2
	}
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
