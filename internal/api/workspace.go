package api

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/store"
)

// Workspace is the workspace a request is addressed to.
type Workspace struct {
	ID   string
	Slug string
	DB   *store.DB
}

type workspaceKey struct{}

// WorkspaceFrom returns the request's workspace. It is set for every
// request under /v1.
func WorkspaceFrom(ctx context.Context) (Workspace, bool) {
	w, ok := ctx.Value(workspaceKey{}).(Workspace)
	return w, ok
}

// WorkspaceDirectory finds workspaces and members' roles in the control
// plane. *store.DB implements it.
type WorkspaceDirectory interface {
	GetWorkspaceBySlug(ctx context.Context, slug string) (store.WorkspaceBySlug, error)
	GetMemberRole(ctx context.Context, workspaceID, accountID string) (string, error)
	ListWorkspaceMembers(ctx context.Context, workspaceID, role string, after *store.MemberCursor, limit int) ([]store.WorkspaceMember, error)
	CountWorkspaceOwners(ctx context.Context, workspaceID string) (int, error)
	ApplyMemberChange(ctx context.Context, workspaceID, accountID, role string, seq int64, at time.Time) error
	AddMember(ctx context.Context, workspaceID, accountID, role string, seq int64, at time.Time) error
	EraseAccount(ctx context.Context, workspaceID, accountID string) error
	GetAccount(ctx context.Context, id string) (store.Account, error)
	IsMemberEmail(ctx context.Context, workspaceID, email string) (bool, error)
}

// WorkspacePools opens workspace databases. *tenancy.Pools implements it.
type WorkspacePools interface {
	Get(ctx context.Context, workspaceID, dsnRef string) (*store.DB, error)
}

// WorkspaceRouting says how a request's host maps to a workspace slug.
type WorkspaceRouting struct {
	// BaseDomain, when set, maps <slug>.<BaseDomain> to the workspace <slug>.
	BaseDomain string
	// DefaultSlug is used for requests whose host is not under BaseDomain,
	// for example a self-hosted install with a single workspace.
	DefaultSlug string
}

// slugFor returns the workspace slug for a request host.
func (wr WorkspaceRouting) slugFor(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if wr.BaseDomain != "" {
		if slug, ok := strings.CutSuffix(host, "."+strings.ToLower(wr.BaseDomain)); ok && slug != "" && !strings.Contains(slug, ".") {
			return slug
		}
	}
	return wr.DefaultSlug
}

func withWorkspace(next http.Handler, routing WorkspaceRouting, dir WorkspaceDirectory, pools WorkspacePools, msgs Messages, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slug := routing.slugFor(r.Host)
		if slug == "" {
			writeProblem(w, r, msgs, http.StatusNotFound, "problem.workspace_unknown")
			return
		}
		ws, err := dir.GetWorkspaceBySlug(r.Context(), slug)
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, r, msgs, http.StatusNotFound, "problem.workspace_unknown")
			return
		}
		if err != nil {
			log.ErrorContext(r.Context(), "look up workspace", "slug", slug, "err", err)
			writeProblem(w, r, msgs, http.StatusInternalServerError, "problem.internal")
			return
		}
		if ws.Status != "active" {
			writeProblem(w, r, msgs, http.StatusServiceUnavailable, "problem.workspace_unavailable")
			return
		}
		db, err := pools.Get(r.Context(), ws.ID, ws.DSNRef)
		if err != nil {
			log.ErrorContext(r.Context(), "open workspace database", "workspace", ws.ID, "err", err)
			writeProblem(w, r, msgs, http.StatusServiceUnavailable, "problem.workspace_unavailable")
			return
		}
		ctx := context.WithValue(r.Context(), workspaceKey{}, Workspace{ID: ws.ID, Slug: ws.Slug, DB: db})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
