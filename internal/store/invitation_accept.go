package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// PendingInvitationByEmail returns the pending invitation for the email
// address, compared case-insensitively, or ErrNotFound.
func (db *DB) PendingInvitationByEmail(ctx context.Context, email string, now time.Time) (Invitation, error) {
	rows, err := db.pool.Query(ctx, `SELECT `+invitationColumns+` FROM invitations WHERE lower(email) = lower($1)
		AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > $2 ORDER BY created_at DESC LIMIT 1`, email, now)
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

// MarkInvitationAccepted records who accepted an invitation.
func (tx *Tx) MarkInvitationAccepted(ctx context.Context, id, actorID string, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE invitations SET accepted_at = $3, accepted_actor_id = $2 WHERE id = $1`, id, actorID, at); err != nil {
		return fmt.Errorf("store: accept invitation: %w", err)
	}
	return nil
}

// HumanActorByAccount returns the workspace's human actor for an account,
// or ErrNotFound.
func (tx *Tx) HumanActorByAccount(ctx context.Context, accountID string) (Actor, error) {
	var a Actor
	err := tx.tx.QueryRow(ctx, `SELECT id::text, kind, display_name, status, account_id::text FROM actors WHERE account_id = $1 FOR UPDATE`,
		accountID).Scan(&a.ID, &a.Kind, &a.DisplayName, &a.Status, &a.AccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Actor{}, ErrNotFound
	}
	if err != nil {
		return Actor{}, fmt.Errorf("store: actor by account: %w", err)
	}
	return a, nil
}

// NewAccount is an account to create when a person accepts an invitation.
type NewAccount struct {
	ID          string
	Email       string
	DisplayName string
	Locale      string
	TimeZone    string
	CreatedAt   time.Time
}

// EnsureAccount returns the account with the email address, creating it
// when there is none.
func (db *DB) EnsureAccount(ctx context.Context, a NewAccount) (Account, error) {
	_, err := db.pool.Exec(ctx, `INSERT INTO accounts (id, email, display_name, locale, time_zone, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $6) ON CONFLICT (email) DO NOTHING`,
		a.ID, a.Email, a.DisplayName, a.Locale, a.TimeZone, a.CreatedAt)
	if err != nil {
		return Account{}, fmt.Errorf("store: create account: %w", err)
	}
	return db.GetAccountByEmail(ctx, a.Email)
}

// AddMember adds a member to a workspace, or sets their role, for a
// member.added event. Like ApplyMemberChange, it never undoes a newer
// change.
func (db *DB) AddMember(ctx context.Context, workspaceID, accountID, role string, seq int64, at time.Time) error {
	_, err := db.pool.Exec(ctx, `INSERT INTO workspace_members (workspace_id, account_id, role, event_seq, created_at, updated_at)
		SELECT $1, id, $3, $4, $5, $5 FROM accounts WHERE id = $2 -- nothing if the account was erased meanwhile
		ON CONFLICT (workspace_id, account_id) DO UPDATE SET role = excluded.role, event_seq = excluded.event_seq,
			updated_at = excluded.updated_at, version = workspace_members.version + 1
		WHERE workspace_members.event_seq IS NULL OR workspace_members.event_seq < excluded.event_seq`,
		workspaceID, accountID, role, seq, at)
	if err != nil {
		return fmt.Errorf("store: add member: %w", err)
	}
	return nil
}
