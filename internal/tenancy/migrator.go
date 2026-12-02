package tenancy

import (
	"context"
	"fmt"
	"io/fs"
	"strings"

	"github.com/meadowboard/server/internal/store"
)

// Workspace identifies one workspace database. Err is set when the
// workspace is known but its database cannot be reached, for example
// because its connection string could not be resolved.
type Workspace struct {
	ID  string
	DSN string
	Err error
}

// WorkspaceLister returns every workspace whose database must be migrated.
type WorkspaceLister interface {
	ListWorkspaces(ctx context.Context) ([]Workspace, error)
}

// Migrator brings the control-plane database and every workspace database
// up to the current schema.
type Migrator struct {
	ControlPlane           *store.DB
	ControlPlaneMigrations fs.FS
	Workspaces             WorkspaceLister
	WorkspaceMigrations    fs.FS
}

// Report is the outcome of a migration run.
type Report struct {
	// ControlPlane lists the control-plane migrations applied in this run.
	ControlPlane []int
	// Workspaces has one entry per workspace, in the order they were listed.
	Workspaces []WorkspaceResult
}

// WorkspaceResult is the outcome for a single workspace database.
type WorkspaceResult struct {
	ID      string
	Applied []int
	Err     error
}

// WorkspacesFailedError reports the workspaces whose migration failed. The
// error for each one is in the Report.
type WorkspacesFailedError struct {
	IDs []string
}

func (e *WorkspacesFailedError) Error() string {
	return fmt.Sprintf("tenancy: migration failed for %d workspace(s): %s", len(e.IDs), strings.Join(e.IDs, ", "))
}

// Run migrates the control-plane database first. If that fails, nothing
// else runs. It then migrates each workspace database in turn. A failing
// workspace does not stop the others: Run finishes every workspace and
// returns a *WorkspacesFailedError naming the ones that failed, with the
// details in the Report.
func (m *Migrator) Run(ctx context.Context) (Report, error) {
	var report Report

	applied, err := m.ControlPlane.Migrate(ctx, m.ControlPlaneMigrations)
	report.ControlPlane = applied
	if err != nil {
		return report, fmt.Errorf("tenancy: migrate control plane: %w", err)
	}

	workspaces, err := m.Workspaces.ListWorkspaces(ctx)
	if err != nil {
		return report, fmt.Errorf("tenancy: list workspaces: %w", err)
	}

	var failed []string
	for _, ws := range workspaces {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		applied, err := m.migrateWorkspace(ctx, ws)
		report.Workspaces = append(report.Workspaces, WorkspaceResult{ID: ws.ID, Applied: applied, Err: err})
		if err != nil {
			failed = append(failed, ws.ID)
		}
	}
	if len(failed) > 0 {
		return report, &WorkspacesFailedError{IDs: failed}
	}
	return report, nil
}

func (m *Migrator) migrateWorkspace(ctx context.Context, ws Workspace) ([]int, error) {
	if ws.Err != nil {
		return nil, ws.Err
	}
	db, err := store.Open(ctx, ws.DSN)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return db.Migrate(ctx, m.WorkspaceMigrations)
}
