package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// InvitationEmailTarget is the outbox target of the email that tells an
// invited person about their invitation (specs/members.md).
const InvitationEmailTarget = "invitation_email"

// InvitationEmail is a pending invitation email.
type InvitationEmail struct {
	EventSeq   int64
	Attempts   int // including this one
	Invitation Invitation
	// Inviter is the inviter's human actor.
	Inviter Actor
}

// ClaimInvitationEmails returns up to limit invitation emails that are
// due, and leases them until now+lease, so that another server instance
// doesn't send them too. A claimed email counts as an attempt.
func (db *DB) ClaimInvitationEmails(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]InvitationEmail, error) {
	rows, err := db.pool.Query(ctx, `WITH due AS (
			SELECT event_seq, target FROM outbox
			WHERE delivered_at IS NULL AND target = $4 AND (next_attempt_at IS NULL OR next_attempt_at <= $1)
			ORDER BY next_attempt_at NULLS FIRST, event_seq
			LIMIT $3 FOR UPDATE SKIP LOCKED
		), claimed AS (
			UPDATE outbox o SET attempts = o.attempts + 1, next_attempt_at = $2
			FROM due WHERE o.event_seq = due.event_seq AND o.target = due.target
			RETURNING o.event_seq, o.attempts
		)
		SELECT c.event_seq, c.attempts,
			i.id::text, i.email, i.role, i.invited_by_actor_id::text, i.created_at, i.expires_at, i.accepted_at, i.accepted_actor_id::text, i.revoked_at,
			a.id::text, a.kind, a.display_name, a.status, coalesce(a.account_id::text, '')
		FROM claimed c
		JOIN events e ON e.seq = c.event_seq
		JOIN invitations i ON e.subject_kind = 'invitation' AND i.id = e.subject_id
		JOIN actors a ON a.id = i.invited_by_actor_id
		ORDER BY c.event_seq`, now, now.Add(lease), limit, InvitationEmailTarget)
	if err != nil {
		return nil, fmt.Errorf("store: claim invitation emails: %w", err)
	}
	emails, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (InvitationEmail, error) {
		var m InvitationEmail
		i, a := &m.Invitation, &m.Inviter
		return m, r.Scan(&m.EventSeq, &m.Attempts,
			&i.ID, &i.Email, &i.Role, &i.InvitedByID, &i.CreatedAt, &i.ExpiresAt, &i.AcceptedAt, &i.AcceptedActorID, &i.RevokedAt,
			&a.ID, &a.Kind, &a.DisplayName, &a.Status, &a.AccountID)
	})
	if err != nil {
		return nil, fmt.Errorf("store: claim invitation emails: %w", err)
	}
	return emails, nil
}

// RetryOutboxDelivery schedules another attempt of a claimed outbox row.
func (db *DB) RetryOutboxDelivery(ctx context.Context, seq int64, target string, at time.Time) error {
	if _, err := db.pool.Exec(ctx, `UPDATE outbox SET next_attempt_at = $3 WHERE event_seq = $1 AND target = $2 AND delivered_at IS NULL`,
		seq, target, at); err != nil {
		return fmt.Errorf("store: retry outbox row: %w", err)
	}
	return nil
}
