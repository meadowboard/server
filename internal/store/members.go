package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// WorkspaceMember is a person's membership of a workspace, from the
// control plane.
type WorkspaceMember struct {
	AccountID string
	Email     string
	Role      string // owner, admin, member or guest
	JoinedAt  time.Time
}

// MemberCursor is the position after which ListWorkspaceMembers continues.
type MemberCursor struct {
	JoinedAt  time.Time
	AccountID string
}

// ListWorkspaceMembers returns up to limit members of a workspace, oldest
// membership first, then by account id. A non-empty role keeps only
// members with that role.
func (db *DB) ListWorkspaceMembers(ctx context.Context, workspaceID, role string, after *MemberCursor, limit int) ([]WorkspaceMember, error) {
	query := `SELECT m.account_id::text, a.email::text, m.role, m.created_at
		FROM workspace_members m JOIN accounts a ON a.id = m.account_id
		WHERE m.workspace_id = $1 AND ($2 = '' OR m.role = $2)`
	args := []any{workspaceID, role, limit}
	if after != nil {
		query += ` AND (m.created_at, m.account_id) > ($4, $5::uuid)`
		args = append(args, after.JoinedAt, after.AccountID)
	}
	rows, err := db.pool.Query(ctx, query+` ORDER BY m.created_at, m.account_id LIMIT $3`, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list members: %w", err)
	}
	members, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (WorkspaceMember, error) {
		var m WorkspaceMember
		return m, r.Scan(&m.AccountID, &m.Email, &m.Role, &m.JoinedAt)
	})
	if err != nil {
		return nil, fmt.Errorf("store: list members: %w", err)
	}
	return members, nil
}

// HumanActorsByAccount returns the workspace's human actors for the given
// accounts, keyed by account id. Accounts without an actor are left out.
func (db *DB) HumanActorsByAccount(ctx context.Context, accountIDs []string) (map[string]Actor, error) {
	rows, err := db.pool.Query(ctx, `SELECT id::text, kind, display_name, status, account_id::text
		FROM actors WHERE account_id = ANY($1::uuid[])`, accountIDs)
	if err != nil {
		return nil, fmt.Errorf("store: actors by account: %w", err)
	}
	actors, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Actor, error) {
		var a Actor
		return a, r.Scan(&a.ID, &a.Kind, &a.DisplayName, &a.Status, &a.AccountID)
	})
	if err != nil {
		return nil, fmt.Errorf("store: actors by account: %w", err)
	}
	out := make(map[string]Actor, len(actors))
	for _, a := range actors {
		out[a.AccountID] = a
	}
	return out, nil
}
