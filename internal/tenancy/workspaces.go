package tenancy

import (
	"context"
	"fmt"

	"github.com/meadowboard/server/internal/store"
)

// WorkspaceRoutes lists the workspaces recorded in the control plane.
// *store.DB implements it.
type WorkspaceRoutes interface {
	ListMigratableWorkspaces(ctx context.Context) ([]store.WorkspaceRoute, error)
}

// ControlPlaneWorkspaces lists workspaces from the control-plane database
// and resolves each one's connection string reference to a DSN.
type ControlPlaneWorkspaces struct {
	Routes WorkspaceRoutes
	// ResolveDSN turns a workspace's db_dsn_ref into a connection string,
	// for example by reading it from a secret store.
	ResolveDSN func(ctx context.Context, ref string) (string, error)
}

// ListWorkspaces implements WorkspaceLister. A workspace whose DSN cannot
// be resolved is still returned, with Err set, so that the migrator reports
// it and carries on with the others.
func (c ControlPlaneWorkspaces) ListWorkspaces(ctx context.Context) ([]Workspace, error) {
	routes, err := c.Routes.ListMigratableWorkspaces(ctx)
	if err != nil {
		return nil, fmt.Errorf("tenancy: list workspaces: %w", err)
	}
	workspaces := make([]Workspace, 0, len(routes))
	for _, r := range routes {
		ws := Workspace{ID: r.ID}
		dsn, err := c.ResolveDSN(ctx, r.DSNRef)
		if err != nil {
			ws.Err = fmt.Errorf("tenancy: resolve database of workspace %s: %w", r.Slug, err)
		} else {
			ws.DSN = dsn
		}
		workspaces = append(workspaces, ws)
	}
	return workspaces, nil
}
