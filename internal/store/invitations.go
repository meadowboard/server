package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// InvitationValidity is how long an invitation can be accepted
// (specs/members.md).
const InvitationValidity = 14 * 24 * time.Hour

// Invitation is an invitation to join the workspace.
type Invitation struct {
	ID              string
	Email           string
	Role            string
	InvitedByID     string
	CreatedAt       time.Time
	ExpiresAt       time.Time
	AcceptedAt      *time.Time
	AcceptedActorID *string
	RevokedAt       *time.Time
}

const invitationColumns = `id::text, email, role, invited_by_actor_id::text, created_at, expires_at, accepted_at, accepted_actor_id::text, revoked_at`

func scanInvitation(r pgx.CollectableRow) (Invitation, error) {
	var i Invitation
	return i, r.Scan(&i.ID, &i.Email, &i.Role, &i.InvitedByID, &i.CreatedAt, &i.ExpiresAt, &i.AcceptedAt, &i.AcceptedActorID, &i.RevokedAt)
}

// HasPendingInvitation reports whether a pending invitation exists for the
// email address, compared case-insensitively.
func (tx *Tx) HasPendingInvitation(ctx context.Context, email string, now time.Time) (bool, error) {
	var ok bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM invitations WHERE lower(email) = lower($1)
		AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > $2)`, email, now).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("store: read invitations: %w", err)
	}
	return ok, nil
}

// InsertInvitation stores a new invitation.
func (tx *Tx) InsertInvitation(ctx context.Context, i Invitation) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO invitations (id, email, role, invited_by_actor_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)`, i.ID, i.Email, i.Role, i.InvitedByID, i.CreatedAt, i.ExpiresAt)
	if err != nil {
		return fmt.Errorf("store: insert invitation: %w", err)
	}
	return nil
}

// LockInvitation returns an invitation and locks it until the transaction
// ends, or returns ErrNotFound.
func (tx *Tx) LockInvitation(ctx context.Context, id string) (Invitation, error) {
	rows, err := tx.tx.Query(ctx, `SELECT `+invitationColumns+` FROM invitations WHERE id = $1 FOR UPDATE`, id)
	if err != nil {
		return Invitation{}, fmt.Errorf("store: read invitation: %w", err)
	}
	inv, err := pgx.CollectExactlyOneRow(rows, scanInvitation)
	if errors.Is(err, pgx.ErrNoRows) {
		return Invitation{}, ErrNotFound
	}
	if err != nil {
		return Invitation{}, fmt.Errorf("store: read invitation: %w", err)
	}
	return inv, nil
}

// RevokeInvitation marks an invitation revoked.
func (tx *Tx) RevokeInvitation(ctx context.Context, id string, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE invitations SET revoked_at = $2 WHERE id = $1`, id, at); err != nil {
		return fmt.Errorf("store: revoke invitation: %w", err)
	}
	return nil
}

// InvitationCursor is the position after an invitation in the pending
// list.
type InvitationCursor struct {
	CreatedAt time.Time
	ID        string
}

// ListPendingInvitations returns pending invitations, oldest first.
func (db *DB) ListPendingInvitations(ctx context.Context, now time.Time, after *InvitationCursor, limit int) ([]Invitation, error) {
	args := []any{now, limit}
	cond := ""
	if after != nil {
		cond = ` AND (created_at, id) > ($3, $4)`
		args = append(args, after.CreatedAt, after.ID)
	}
	rows, err := db.pool.Query(ctx, `SELECT `+invitationColumns+` FROM invitations
		WHERE accepted_at IS NULL AND revoked_at IS NULL AND expires_at > $1`+cond+`
		ORDER BY created_at, id LIMIT $2`, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list invitations: %w", err)
	}
	list, err := pgx.CollectRows(rows, scanInvitation)
	if err != nil {
		return nil, fmt.Errorf("store: list invitations: %w", err)
	}
	return list, nil
}
