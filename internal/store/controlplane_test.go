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

func TestGetMemberRole(t *testing.T) {
	ctx := context.Background()
	db := migratedControlPlane(t)
	const ws, member, outsider = "0193a5e0-0000-7000-8000-0000000c0001", "0193a5e0-0000-7000-8000-0000000c0101", "0193a5e0-0000-7000-8000-0000000c0102"
	insertWorkspace(t, db, ws, "acme", "active")
	insertAccount(t, db, member, "member@example.com")
	insertAccount(t, db, outsider, "outsider@example.com")
	if _, err := db.pool.Exec(ctx, `INSERT INTO workspace_members (workspace_id, account_id, role, created_at, updated_at) VALUES ($1, $2, 'guest', $3, $3)`, ws, member, testTime); err != nil {
		t.Fatal(err)
	}
	if role, err := db.GetMemberRole(ctx, ws, member); err != nil || role != "guest" {
		t.Fatalf("GetMemberRole(member) = %q, %v", role, err)
	}
	if _, err := db.GetMemberRole(ctx, ws, outsider); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetMemberRole(outsider) error = %v, want ErrNotFound", err)
	}
	if m, err := db.GetMemberLocale(ctx, ws, member); err != nil || m.Role != "guest" || m.Locale == "" {
		t.Fatalf("GetMemberLocale(member) = %+v, %v", m, err)
	}
	if _, err := db.GetMemberLocale(ctx, ws, outsider); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetMemberLocale(outsider) error = %v, want ErrNotFound", err)
	}
	for email, want := range map[string]bool{"member@example.com": true, "MEMBER@Example.com": true, "outsider@example.com": false, "nobody@example.com": false} {
		if got, err := db.IsMemberEmail(ctx, ws, email); err != nil || got != want {
			t.Errorf("IsMemberEmail(%s) = %v, %v", email, got, err)
		}
	}
}

func TestApplyMemberChange(t *testing.T) {
	ctx := context.Background()
	db := migratedControlPlane(t)
	const ws, ada, grace = "0193a5e0-0000-7000-8000-0000000c0001", "0193a5e0-0000-7000-8000-0000000c0101", "0193a5e0-0000-7000-8000-0000000c0102"
	insertWorkspace(t, db, ws, "acme", "active")
	insertAccount(t, db, ada, "ada@example.com")
	insertAccount(t, db, grace, "grace@example.com")
	for _, a := range []string{ada, grace} {
		if _, err := db.pool.Exec(ctx, `INSERT INTO workspace_members (workspace_id, account_id, role, created_at, updated_at) VALUES ($1, $2, 'owner', $3, $3)`, ws, a, testTime); err != nil {
			t.Fatal(err)
		}
	}
	role := func(account string) string {
		t.Helper()
		r, err := db.GetMemberRole(ctx, ws, account)
		if errors.Is(err, ErrNotFound) {
			return ""
		}
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if n, err := db.CountWorkspaceOwners(ctx, ws); err != nil || n != 2 {
		t.Fatalf("owners = %d, %v", n, err)
	}
	if err := db.ApplyMemberChange(ctx, ws, grace, "admin", 10, testTime); err != nil || role(grace) != "admin" {
		t.Fatalf("after seq 10: %q, %v", role(grace), err)
	}
	// An older change, applied late or again, doesn't undo a newer one.
	if err := db.ApplyMemberChange(ctx, ws, grace, "guest", 9, testTime); err != nil || role(grace) != "admin" {
		t.Fatalf("after seq 9: %q, %v", role(grace), err)
	}
	if err := db.ApplyMemberChange(ctx, ws, grace, "", 8, testTime); err != nil || role(grace) != "admin" {
		t.Fatalf("after an older removal: %q, %v", role(grace), err)
	}
	if err := db.ApplyMemberChange(ctx, ws, grace, "", 11, testTime); err != nil || role(grace) != "" {
		t.Fatalf("after the removal: %q, %v", role(grace), err)
	}
	if n, err := db.CountWorkspaceOwners(ctx, ws); err != nil || n != 1 {
		t.Fatalf("owners = %d, %v", n, err)
	}
}

func TestAddMemberAndEnsureAccount(t *testing.T) {
	ctx := context.Background()
	db := migratedControlPlane(t)
	const ws, kai = "0193a5e0-0000-7000-8000-0000000c0001", "0193a5e0-0000-7000-8000-0000000c0103"
	insertWorkspace(t, db, ws, "acme", "active")

	acc, err := db.EnsureAccount(ctx, NewAccount{ID: kai, Email: "Kai@Example.com", DisplayName: "Kai", Locale: "de", TimeZone: "UTC", CreatedAt: testTime})
	if err != nil || acc.ID != kai || acc.Email != "Kai@Example.com" || acc.Locale != "de" {
		t.Fatalf("EnsureAccount = %+v, %v", acc, err)
	}
	// An existing account is returned as it is.
	again, err := db.EnsureAccount(ctx, NewAccount{ID: "0193a5e0-0000-7000-8000-0000000c0104", Email: "kai@example.com", DisplayName: "Other", Locale: "en", TimeZone: "UTC", CreatedAt: testTime})
	if err != nil || again != acc {
		t.Fatalf("EnsureAccount again = %+v, %v", again, err)
	}

	if err := db.AddMember(ctx, ws, kai, "guest", 20, testTime); err != nil {
		t.Fatal(err)
	}
	if role, err := db.GetMemberRole(ctx, ws, kai); err != nil || role != "guest" {
		t.Fatalf("role = %q, %v", role, err)
	}
	// Applied again or late, an addition doesn't undo a newer change.
	if err := db.ApplyMemberChange(ctx, ws, kai, "admin", 21, testTime); err != nil {
		t.Fatal(err)
	}
	if err := db.AddMember(ctx, ws, kai, "guest", 20, testTime); err != nil {
		t.Fatal(err)
	}
	if role, err := db.GetMemberRole(ctx, ws, kai); err != nil || role != "admin" {
		t.Fatalf("role after a stale addition = %q, %v", role, err)
	}
}
