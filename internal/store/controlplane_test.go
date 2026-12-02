package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestControlPlaneMigrations_ApplyToAnEmptyDatabase(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)

	applied, err := db.Migrate(ctx, ControlPlaneMigrations)
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if len(applied) == 0 {
		t.Fatal("no control-plane migrations applied")
	}
	for _, table := range []string{"accounts", "account_credentials", "oidc_providers", "workspaces", "workspace_members", "sessions"} {
		var exists bool
		if err := db.pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil || !exists {
			t.Errorf("table %s exists = %v (err %v), want it created", table, exists, err)
		}
	}
}

func TestControlPlane_AccountEmailIsUniqueIgnoringCase(t *testing.T) {
	ctx := context.Background()
	db := migratedControlPlane(t)

	insertAccount(t, db, "0193a5e0-0000-7000-8000-000000000001", "Ada@Example.org")
	_, err := db.pool.Exec(ctx, `INSERT INTO accounts (id, email, display_name, locale, time_zone, created_at, updated_at)
		VALUES ('0193a5e0-0000-7000-8000-000000000002', 'ada@example.org', 'Ada', 'en', 'UTC', $1, $1)`, testTime)
	if !isUniqueViolation(err) {
		t.Fatalf("second account with the same email in another case: err = %v, want a unique violation", err)
	}
}

func TestControlPlane_RejectsUnknownWorkspaceStatus(t *testing.T) {
	ctx := context.Background()
	db := migratedControlPlane(t)

	_, err := db.pool.Exec(ctx, `INSERT INTO workspaces (id, slug, name, region, db_dsn_ref, status, created_at, updated_at)
		VALUES ('0193a5e0-0000-7000-8000-0000000000a1', 'acme', 'Acme', 'eu', 'ref:acme', 'archived', $1, $1)`, testTime)
	var pgErr *pgconn.PgError
	if !asPgError(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatalf("err = %v, want a check violation", err)
	}
}

func TestListMigratableWorkspaces_ReturnsActiveAndSuspendedInSlugOrder(t *testing.T) {
	ctx := context.Background()
	db := migratedControlPlane(t)
	insertWorkspace(t, db, "0193a5e0-0000-7000-8000-0000000000b1", "zeta", "active")
	insertWorkspace(t, db, "0193a5e0-0000-7000-8000-0000000000b2", "alpha", "suspended")
	insertWorkspace(t, db, "0193a5e0-0000-7000-8000-0000000000b3", "gone", "deleting")

	got, err := db.ListMigratableWorkspaces(ctx)
	if err != nil {
		t.Fatalf("ListMigratableWorkspaces: %v", err)
	}
	want := []WorkspaceRoute{
		{ID: "0193a5e0-0000-7000-8000-0000000000b2", Slug: "alpha", DSNRef: "ref:alpha"},
		{ID: "0193a5e0-0000-7000-8000-0000000000b1", Slug: "zeta", DSNRef: "ref:zeta"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("workspaces = %+v, want %+v", got, want)
	}
}

var testTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func migratedControlPlane(t *testing.T) *DB {
	t.Helper()
	db := openTestDB(t)
	if _, err := db.Migrate(context.Background(), ControlPlaneMigrations); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return db
}

func insertAccount(t *testing.T, db *DB, id, email string) {
	t.Helper()
	_, err := db.pool.Exec(context.Background(), `INSERT INTO accounts (id, email, display_name, locale, time_zone, created_at, updated_at)
		VALUES ($1, $2, 'Ada', 'en', 'UTC', $3, $3)`, id, email, testTime)
	if err != nil {
		t.Fatalf("insert account: %v", err)
	}
}

func insertWorkspace(t *testing.T, db *DB, id, slug, status string) {
	t.Helper()
	_, err := db.pool.Exec(context.Background(), `INSERT INTO workspaces (id, slug, name, region, db_dsn_ref, status, created_at, updated_at)
		VALUES ($1, $2, $2, 'eu', 'ref:' || $2, $3, $4, $4)`, id, slug, status, testTime)
	if err != nil {
		t.Fatalf("insert workspace: %v", err)
	}
}

func TestGetWorkspaceBySlug(t *testing.T) {
	ctx := context.Background()
	db := migratedControlPlane(t)
	insertWorkspace(t, db, "0193a5e0-0000-7000-8000-0000000000c1", "acme", "suspended")

	got, err := db.GetWorkspaceBySlug(ctx, "acme")
	if err != nil {
		t.Fatalf("GetWorkspaceBySlug: %v", err)
	}
	want := WorkspaceBySlug{WorkspaceRoute: WorkspaceRoute{ID: "0193a5e0-0000-7000-8000-0000000000c1", Slug: "acme", DSNRef: "ref:acme"}, Status: "suspended"}
	if got != want {
		t.Fatalf("workspace = %+v, want %+v", got, want)
	}
	if _, err := db.GetWorkspaceBySlug(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown slug: err = %v, want ErrNotFound", err)
	}
}
