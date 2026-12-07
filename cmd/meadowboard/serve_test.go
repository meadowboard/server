package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/store/storetest"
)

func TestMain(m *testing.M) { storetest.Main(m) }

func TestServe_MigratesServesAndShutsDown(t *testing.T) {
	dsn := storetest.NewDatabase(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, config{ControlPlaneURL: dsn, MigrateOnStart: true}, ln,
			func(string) string { return "" }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String()+"/readyz", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	var status int
	var requestID string
	for range 100 {
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			status, requestID = resp.StatusCode, resp.Header.Get("Meadowboard-Request-Id")
			_ = resp.Body.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if status != http.StatusOK {
		t.Fatalf("GET /readyz status = %d, want 200", status)
	}
	if len(requestID) != 36 {
		t.Fatalf("GET /readyz request id = %q, want a UUID", requestID)
	}

	// The control plane was migrated: its workspaces table can be read.
	db, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	if _, err := db.ListMigratableWorkspaces(ctx); err != nil {
		t.Fatalf("control plane not migrated: %v", err)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve returned %v, want a clean shutdown", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not shut down")
	}
}

func TestServe_FailsWhenControlPlaneIsUnreachable(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()
	err = serve(context.Background(), config{ControlPlaneURL: "postgres://nobody@127.0.0.1:1/none?connect_timeout=2", MigrateOnStart: true}, ln,
		func(string) string { return "" }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil {
		t.Fatal("serve succeeded, want an error")
	}
}

func TestMigrateCommand_MigratesAndExits(t *testing.T) {
	dsn := storetest.NewDatabase(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := migrateOnly(ctx, dsn, func(string) string { return "" }, log); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	db, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	if _, err := db.ListMigratableWorkspaces(ctx); err != nil {
		t.Fatalf("control plane not migrated: %v", err)
	}
	// Running it again changes nothing and succeeds.
	if err := migrateOnly(ctx, dsn, func(string) string { return "" }, log); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
}

func TestServe_ServesTheWebClientBesideTheAPI(t *testing.T) {
	dsn := storetest.NewDatabase(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	client := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>Meadowboard</title>")}}
	go func() {
		done <- serve(ctx, config{ControlPlaneURL: dsn, MigrateOnStart: true, WebClient: client}, ln,
			func(string) string { return "" }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("serve: %v", err)
		}
	}()
	base := "http://" + ln.Addr().String()
	get := func(path string) (int, string, string) {
		t.Helper()
		for range 100 {
			resp, err := http.Get(base + path)
			if err != nil {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			return resp.StatusCode, resp.Header.Get("Content-Type"), string(body)
		}
		t.Fatalf("GET %s: server did not answer", path)
		return 0, "", ""
	}

	if status, ctype, body := get("/projects/abc"); status != 200 || !strings.HasPrefix(ctype, "text/html") ||
		!strings.Contains(body, "<title>Meadowboard</title>") {
		t.Errorf("GET /projects/abc = %d %s %q, want the client", status, ctype, body)
	}
	if status, _, _ := get("/healthz"); status != 200 {
		t.Errorf("GET /healthz = %d, want 200", status)
	}
	// The API keeps its own paths: an unknown workspace is a problem
	// document, not the client.
	if status, ctype, _ := get("/v1/me"); status == 200 || ctype != "application/problem+json" {
		t.Errorf("GET /v1/me = %d %s, want a problem document", status, ctype)
	}
}
