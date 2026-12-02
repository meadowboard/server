// Package storetest runs PostgreSQL in a container for integration tests.
//
// A test package calls Main from its TestMain to start one server for the
// whole package, and each test calls NewDatabase to get a fresh, empty
// database on that server. Tests never share database state.
//
// The image defaults to the newest supported PostgreSQL release. Set
// MB_TEST_PG_IMAGE (for example postgres:16) to test another version.
// Integration tests are skipped with go test -short.
package storetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"log"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// DefaultImage is used when MB_TEST_PG_IMAGE is not set.
const DefaultImage = "postgres:19"

// adminDSN points at the maintenance database of the running server.
var adminDSN string

// Main starts PostgreSQL, runs the package's tests and stops the server.
// Call it from TestMain.
func Main(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		os.Exit(m.Run())
	}

	image := os.Getenv("MB_TEST_PG_IMAGE")
	if image == "" {
		image = DefaultImage
	}

	ctx := context.Background()
	container, err := tcpostgres.Run(ctx, image,
		tcpostgres.WithDatabase("postgres"),
		tcpostgres.WithUsername("meadowboard"),
		tcpostgres.WithPassword("meadowboard"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(2*time.Minute),
		),
	)
	if err != nil {
		log.Fatalf("storetest: start %q: %v", image, err) //nolint:gosec // test helper; the image name comes from the developer's own environment
	}

	adminDSN, err = container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		_ = testcontainers.TerminateContainer(container)
		log.Fatalf("storetest: connection string: %v", err)
	}

	code := m.Run()
	if err := testcontainers.TerminateContainer(container); err != nil {
		log.Printf("storetest: stop container: %v", err)
	}
	os.Exit(code)
}

// NewDatabase creates an empty database for this test and returns its
// connection string. The database is dropped when the test ends. It skips
// the test in -short mode.
func NewDatabase(t testing.TB) string {
	t.Helper()
	if testing.Short() {
		t.Skip("integration test: needs PostgreSQL (run without -short)")
	}
	if adminDSN == "" {
		t.Fatal("storetest: PostgreSQL is not running; call storetest.Main from TestMain")
	}

	name := "test_" + randomSuffix(t)
	ctx := context.Background()
	admin := connect(t, ctx)
	defer func() { _ = admin.Close(ctx) }()
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatalf("storetest: create database: %v", err)
	}

	t.Cleanup(func() {
		admin := connect(t, ctx)
		defer func() { _ = admin.Close(ctx) }()
		if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+ident+" WITH (FORCE)"); err != nil {
			t.Errorf("storetest: drop database: %v", err)
		}
	})

	u, err := url.Parse(adminDSN)
	if err != nil {
		t.Fatalf("storetest: parse connection string: %v", err)
	}
	u.Path = "/" + name
	return u.String()
}

func connect(t testing.TB, ctx context.Context) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(ctx, adminDSN)
	if err != nil {
		t.Fatalf("storetest: connect: %v", err)
	}
	return conn
}

func randomSuffix(t testing.TB) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("storetest: %v", err)
	}
	return hex.EncodeToString(b)
}
