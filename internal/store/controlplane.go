package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/jackc/pgx/v5"
)

//go:embed migrations/controlplane/*.sql
var controlPlaneFiles embed.FS

//go:embed migrations/workspace/*.sql
var workspaceFiles embed.FS

// ControlPlaneMigrations is the schema of the control-plane database.
var ControlPlaneMigrations = mustSub(controlPlaneFiles, "migrations/controlplane")

// WorkspaceMigrations is the schema of every workspace database.
var WorkspaceMigrations = mustSub(workspaceFiles, "migrations/workspace")

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

// WorkspaceRoute says where a workspace's database lives. DSNRef is a
// reference to the connection string in the secret store, not the
// connection string itself.
type WorkspaceRoute struct {
	ID     string
	Slug   string
	DSNRef string
}

// ListMigratableWorkspaces returns every workspace whose database must be
// kept on the current schema: active and suspended ones, but not those
// being deleted. They are ordered by slug.
func (db *DB) ListMigratableWorkspaces(ctx context.Context) ([]WorkspaceRoute, error) {
	rows, err := db.pool.Query(ctx, `SELECT id::text, slug, db_dsn_ref FROM workspaces
		WHERE status IN ('active', 'suspended') ORDER BY slug`)
	if err != nil {
		return nil, fmt.Errorf("store: list workspaces: %w", err)
	}
	routes, err := pgx.CollectRows(rows, pgx.RowToStructByPos[WorkspaceRoute])
	if err != nil {
		return nil, fmt.Errorf("store: list workspaces: %w", err)
	}
	return routes, nil
}

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("store: not found")

// WorkspaceBySlug is a workspace's routing entry with its status.
type WorkspaceBySlug struct {
	WorkspaceRoute
	Status string
}

// GetWorkspaceBySlug returns the routing entry of the workspace with the
// given slug, or ErrNotFound.
func (db *DB) GetWorkspaceBySlug(ctx context.Context, slug string) (WorkspaceBySlug, error) {
	var w WorkspaceBySlug
	err := db.pool.QueryRow(ctx, `SELECT id::text, slug, db_dsn_ref, status FROM workspaces WHERE slug = $1`, slug).
		Scan(&w.ID, &w.Slug, &w.DSNRef, &w.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return WorkspaceBySlug{}, ErrNotFound
	}
	if err != nil {
		return WorkspaceBySlug{}, fmt.Errorf("store: get workspace: %w", err)
	}
	return w, nil
}

// GetMemberRole returns an account's role in a workspace (owner, admin,
// member or guest), or ErrNotFound when the account is not a member.
func (db *DB) GetMemberRole(ctx context.Context, workspaceID, accountID string) (string, error) {
	var role string
	err := db.pool.QueryRow(ctx, `SELECT role FROM workspace_members WHERE workspace_id = $1 AND account_id = $2`, workspaceID, accountID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("store: get member role: %w", err)
	}
	return role, nil
}

// MemberLocale is a workspace member's role and preferred locale.
type MemberLocale struct {
	Role   string
	Locale string // a BCP 47 tag
}

// GetMemberLocale returns an account's role in a workspace and its locale,
// or ErrNotFound when the account is not a member.
func (db *DB) GetMemberLocale(ctx context.Context, workspaceID, accountID string) (MemberLocale, error) {
	var m MemberLocale
	err := db.pool.QueryRow(ctx, `SELECT m.role, a.locale FROM workspace_members m JOIN accounts a ON a.id = m.account_id
		WHERE m.workspace_id = $1 AND m.account_id = $2`, workspaceID, accountID).Scan(&m.Role, &m.Locale)
	if errors.Is(err, pgx.ErrNoRows) {
		return MemberLocale{}, ErrNotFound
	}
	if err != nil {
		return MemberLocale{}, fmt.Errorf("store: get member locale: %w", err)
	}
	return m, nil
}

// CountWorkspaceOwners returns how many owners a workspace has.
func (db *DB) CountWorkspaceOwners(ctx context.Context, workspaceID string) (int, error) {
	var n int
	err := db.pool.QueryRow(ctx, `SELECT count(*) FROM workspace_members WHERE workspace_id = $1 AND role = 'owner'`, workspaceID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: count owners: %w", err)
	}
	return n, nil
}

// ApplyMemberChange applies a membership change recorded by the workspace
// event with seq: it sets the account's role, or removes the membership
// when role is empty. It is skipped when an event after seq already
// changed the membership, so applying it again is harmless.
func (db *DB) ApplyMemberChange(ctx context.Context, workspaceID, accountID, role string, seq int64, at time.Time) error {
	var err error
	if role == "" {
		_, err = db.pool.Exec(ctx, `DELETE FROM workspace_members WHERE workspace_id = $1 AND account_id = $2
			AND (event_seq IS NULL OR event_seq < $3)`, workspaceID, accountID, seq)
	} else {
		_, err = db.pool.Exec(ctx, `UPDATE workspace_members SET role = $3, event_seq = $4, updated_at = $5, version = version + 1
			WHERE workspace_id = $1 AND account_id = $2 AND (event_seq IS NULL OR event_seq < $4)`, workspaceID, accountID, role, seq, at)
	}
	if err != nil {
		return fmt.Errorf("store: apply member change: %w", err)
	}
	return nil
}

// IsMemberEmail reports whether a member of the workspace has the email
// address, compared case-insensitively.
func (db *DB) IsMemberEmail(ctx context.Context, workspaceID, email string) (bool, error) {
	var ok bool
	err := db.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM workspace_members m JOIN accounts a ON a.id = m.account_id
		WHERE m.workspace_id = $1 AND a.email = $2::citext)`, workspaceID, email).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("store: find member by email: %w", err)
	}
	return ok, nil
}

// ErrWorkspaceExists is returned by CreateWorkspace when the slug is taken.
var ErrWorkspaceExists = errors.New("store: workspace exists")

// NewWorkspace is a workspace to add to the control plane.
type NewWorkspace struct {
	ID        string
	Slug      string
	Name      string
	Region    string
	DSNRef    string
	CreatedAt time.Time
}

// CreateWorkspace adds an active workspace to the control plane. It
// returns ErrWorkspaceExists when another workspace has the slug.
func (db *DB) CreateWorkspace(ctx context.Context, w NewWorkspace) error {
	_, err := db.pool.Exec(ctx, `INSERT INTO workspaces (id, slug, name, region, db_dsn_ref, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, 'active', $6, $6)`, w.ID, w.Slug, w.Name, w.Region, w.DSNRef, w.CreatedAt)
	if isUniqueViolation(err) {
		return ErrWorkspaceExists
	}
	if err != nil {
		return fmt.Errorf("store: create workspace: %w", err)
	}
	return nil
}
