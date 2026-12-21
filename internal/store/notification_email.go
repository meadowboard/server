package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// NotificationEmail is a notification claimed for email
// (specs/notifications.md, Email delivery), with the state the mailer
// checks before it emails it.
type NotificationEmail struct {
	ID          string
	RecipientID string
	Reason      string
	EventSeq    int64
	ItemID      *string
	// EventType, SubjectKind and SubjectID describe the event it is about.
	EventType   string
	SubjectKind string
	SubjectID   string
	CreatedAt   time.Time
	// Pending is true while the notification is unread, not archived and
	// not snoozed at the time of the claim.
	Pending bool
}

// ClaimNotificationEmails marks up to limit notifications created at or
// before due as considered for email, oldest first, and returns them. A
// notification is claimed once; another server never gets the same one.
func (db *DB) ClaimNotificationEmails(ctx context.Context, due, now time.Time, limit int) ([]NotificationEmail, error) {
	rows, err := db.pool.Query(ctx, `
		WITH claimed AS (
			UPDATE notifications SET email_checked_at = $2
			WHERE id IN (SELECT id FROM notifications WHERE email_checked_at IS NULL AND created_at <= $1
				ORDER BY created_at, id LIMIT $3 FOR UPDATE SKIP LOCKED)
			RETURNING id, recipient_actor_id, reason, event_seq, item_id, created_at,
				read_at IS NULL AND archived_at IS NULL AND (snoozed_until IS NULL OR snoozed_until <= $2) AS pending)
		SELECT c.id::text, c.recipient_actor_id::text, c.reason, c.event_seq, c.item_id::text, e.type, e.subject_kind, e.subject_id::text,
			c.created_at, c.pending
		FROM claimed c JOIN events e ON e.seq = c.event_seq ORDER BY c.created_at, c.id`, due, now, limit)
	if err != nil {
		return nil, fmt.Errorf("store: claim notification emails: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (NotificationEmail, error) {
		var n NotificationEmail
		err := r.Scan(&n.ID, &n.RecipientID, &n.Reason, &n.EventSeq, &n.ItemID, &n.EventType, &n.SubjectKind, &n.SubjectID,
			&n.CreatedAt, &n.Pending)
		return n, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: claim notification emails: %w", err)
	}
	return out, nil
}

// ReleaseNotificationEmails makes notifications claimed for email
// claimable again, after an email that failed to send.
func (db *DB) ReleaseNotificationEmails(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	if _, err := db.pool.Exec(ctx, `UPDATE notifications SET email_checked_at = NULL WHERE id = ANY($1::uuid[])`, ids); err != nil {
		return fmt.Errorf("store: release notification emails: %w", err)
	}
	return nil
}
