package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ControlPlaneTarget is the outbox target of membership changes that the
// control plane's workspace_members must apply (specs/members.md, Where
// the data lives).
const ControlPlaneTarget = "control_plane"

// memberChangesLockKey serialises membership changes in one workspace
// database. The value is arbitrary but must never change.
const memberChangesLockKey int64 = 0x6d62_6d65_6d62_6572 // "mbmember"

// LockMemberChanges makes other membership changes in this workspace wait
// until the transaction ends.
func (tx *Tx) LockMemberChanges(ctx context.Context) error {
	if _, err := tx.tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", memberChangesLockKey); err != nil {
		return fmt.Errorf("store: lock member changes: %w", err)
	}
	return nil
}

// MemberChange is a committed membership change not yet applied to the
// control plane.
type MemberChange struct {
	Seq         int64
	Type        string // member.added, member.role_changed, member.removed or actor.erased
	ActorID     string // the event is about
	AccountID   string // of the member the event is about
	ActorStatus string // of the member's human actor now
	Payload     json.RawMessage
}

// PendingMemberChanges returns up to limit changes to apply, oldest
// first.
func (db *DB) PendingMemberChanges(ctx context.Context, limit int) ([]MemberChange, error) {
	rows, err := db.pool.Query(ctx, `SELECT e.seq, e.type, e.subject_id::text, coalesce(a.account_id::text, ''), coalesce(a.status, ''), e.payload
		FROM outbox o JOIN events e ON e.seq = o.event_seq
		LEFT JOIN actors a ON e.subject_kind = 'actor' AND a.id = e.subject_id
		WHERE o.target = $1 AND o.delivered_at IS NULL
		ORDER BY o.event_seq LIMIT $2`, ControlPlaneTarget, limit)
	if err != nil {
		return nil, fmt.Errorf("store: pending member changes: %w", err)
	}
	changes, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (MemberChange, error) {
		var c MemberChange
		return c, r.Scan(&c.Seq, &c.Type, &c.ActorID, &c.AccountID, &c.ActorStatus, &c.Payload)
	})
	if err != nil {
		return nil, fmt.Errorf("store: pending member changes: %w", err)
	}
	return changes, nil
}

// MarkOutboxDelivered records that an outbox row was delivered.
func (db *DB) MarkOutboxDelivered(ctx context.Context, seq int64, target string, at time.Time) error {
	if _, err := db.pool.Exec(ctx, `UPDATE outbox SET delivered_at = $3, next_attempt_at = NULL WHERE event_seq = $1 AND target = $2 AND delivered_at IS NULL`,
		seq, target, at); err != nil {
		return fmt.Errorf("store: mark outbox row delivered: %w", err)
	}
	return nil
}
