package tenancy

import (
	"context"
	"log/slog"
	"time"

	"github.com/meadowboard/server/internal/auth"
	"github.com/meadowboard/server/internal/store"
)

// Retention of the data the sweeper deletes (specs/operations.md,
// Retention).
const (
	MutationResultRetention = 90 * 24 * time.Hour
	NotificationRetention   = store.NotificationRetention
	// OAuthRequestRetention is how long an expired authorization request
	// is kept after it expired.
	OAuthRequestRetention = 24 * time.Hour
	// ContactSignInRetention is how long contacts' sign-in codes and
	// sessions are kept after they expired.
	ContactSignInRetention = 24 * time.Hour
	// RegisteredClientRetention is how long a registered OAuth client
	// that holds no grant is kept after it was last used.
	RegisteredClientRetention = 30 * 24 * time.Hour
	// AuthChallengeRetention is how long an expired passkey challenge is
	// kept after it expired.
	AuthChallengeRetention = 24 * time.Hour
)

// ControlPlaneSweep is the control plane's expired data. *store.DB
// (control plane) implements it.
type ControlPlaneSweep interface {
	DeleteExpiredAuthChallenges(ctx context.Context, before time.Time) (int64, error)
}

// WorkspacePools opens workspace databases. *Pools implements it.
type WorkspacePools interface {
	Get(ctx context.Context, workspaceID, dsnRef string) (*store.DB, error)
}

// Sweeper deletes expired data from every workspace database: mutation
// results and notifications older than their retention, expired OAuth
// authorization requests, and registered OAuth clients nobody uses. It
// also deletes expired passkey challenges from the control plane.
type Sweeper struct {
	Routes WorkspaceRoutes
	// ControlPlane, when set, is swept before the workspaces.
	ControlPlane ControlPlaneSweep
	Pools        WorkspacePools
	Now          func() time.Time
	Log          *slog.Logger
}

// SweepResult is the outcome for one workspace.
type SweepResult struct {
	ID     string
	Pruned store.PruneResult
	Err    error
}

// Sweep prunes every workspace once. A workspace that fails is logged and
// reported, and the others are still swept.
func (s *Sweeper) Sweep(ctx context.Context) ([]SweepResult, error) {
	routes, err := s.Routes.ListMigratableWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	now := s.Now()
	if s.ControlPlane != nil {
		if _, err := s.ControlPlane.DeleteExpiredAuthChallenges(ctx, now.Add(-AuthChallengeRetention)); err != nil {
			s.Log.Error("retention sweep failed", "database", "control plane", "error", err)
		}
	}
	results := make([]SweepResult, 0, len(routes))
	for _, r := range routes {
		res := SweepResult{ID: r.ID}
		db, err := s.Pools.Get(ctx, r.ID, r.DSNRef)
		if err == nil {
			res.Pruned, err = db.Prune(ctx, now.Add(-MutationResultRetention), now.Add(-NotificationRetention))
		}
		if err == nil {
			res.Pruned.OAuthRequests, err = db.DeleteExpiredOAuthRequests(ctx, now.Add(-OAuthRequestRetention))
		}
		if err == nil {
			res.Pruned.OAuthClients, err = db.DeleteUnusedRegisteredClients(ctx, now.Add(-RegisteredClientRetention))
		}
		if err == nil {
			res.Pruned.UsedRefreshTokens, err = db.DeleteUsedRefreshTokens(ctx, now.Add(-auth.RefreshTokenTTL))
		}
		if err == nil {
			res.Pruned.ExportFiles, err = db.DeleteExpiredExportFiles(ctx, now)
		}
		if err == nil {
			res.Pruned.HeldSubmissions, err = db.DeleteExpiredHeldSubmissions(ctx, now)
		}
		if err == nil {
			res.Pruned.ContactSignIns, err = db.DeleteExpiredContactSignIns(ctx, now.Add(-ContactSignInRetention))
		}
		if err != nil {
			res.Err = err
			s.Log.Error("retention sweep failed", "workspace", r.Slug, "error", err)
		}
		results = append(results, res)
		if ctx.Err() != nil {
			return results, ctx.Err()
		}
	}
	return results, nil
}

// Run sweeps every workspace now and then once per interval, until ctx
// ends.
func (s *Sweeper) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if _, err := s.Sweep(ctx); err != nil && ctx.Err() == nil {
			s.Log.Error("retention sweep failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
