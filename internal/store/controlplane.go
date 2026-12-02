package store

import (
	"context"
	"embed"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
)

//go:embed migrations/controlplane/*.sql
var controlPlaneFiles embed.FS

// ControlPlaneMigrations is the schema of the control-plane database.
var ControlPlaneMigrations = mustSub(controlPlaneFiles, "migrations/controlplane")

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
