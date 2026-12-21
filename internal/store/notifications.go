package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// NotificationRetention is how long notifications are kept, read or not
// (specs/notifications.md, Rules).
const NotificationRetention = 90 * 24 * time.Hour

// Notification is an entry of a person's inbox.
type Notification struct {
	ID          string
	RecipientID string
	Reason      string
	EventSeq    int64
	ItemID      string // empty when the event is not about an item
	CreatedAt   time.Time
	ReadAt      *time.Time
	Event       Event // the event it is about, filled in by reads
}

// NotificationCursor is the position after which ListNotifications
// continues, newest first.
type NotificationCursor struct {
	CreatedAt time.Time
	ID        string
}

// InsertNotification adds a notification. A second notification for the
// same recipient and event is ignored; it reports whether it was added.
func (tx *Tx) InsertNotification(ctx context.Context, n Notification) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `INSERT INTO notifications (id, recipient_actor_id, reason, event_seq, item_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (recipient_actor_id, event_seq) DO NOTHING`,
		n.ID, n.RecipientID, n.Reason, n.EventSeq, nullIfEmpty(n.ItemID), n.CreatedAt)
	if err != nil {
		return false, fmt.Errorf("store: insert notification: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// GetEventTx returns the event with seq, inside the transaction.
func (tx *Tx) GetEventTx(ctx context.Context, seq int64) (Event, error) {
	rows, err := tx.tx.Query(ctx, `SELECT `+eventColumns+` FROM events e WHERE e.seq = $1`, seq)
	if err != nil {
		return Event{}, fmt.Errorf("store: read event: %w", err)
	}
	e, err := pgx.CollectExactlyOneRow(rows, scanEvent)
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	if err != nil {
		return Event{}, fmt.Errorf("store: read event: %w", err)
	}
	return e, nil
}

// EventVisibleTo reports whether the viewer may see the event with seq
// now, inside the transaction.
func (tx *Tx) EventVisibleTo(ctx context.Context, v Viewer, seq int64) (bool, error) {
	q := newVisibility(v, seq)
	var ok bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events e WHERE e.seq = $1 AND `+q.eventVisible("e")+`)`, q.args...).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("store: event visibility: %w", err)
	}
	return ok, nil
}

// ItemWatchers returns the humans who watch the item.
func (tx *Tx) ItemWatchers(ctx context.Context, itemID string) ([]string, error) {
	rows, err := tx.tx.Query(ctx, `SELECT actor_id::text FROM item_watches WHERE item_id = $1 AND watching ORDER BY actor_id`, itemID)
	if err != nil {
		return nil, fmt.Errorf("store: read item watchers: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: read item watchers: %w", err)
	}
	return ids, nil
}

// ProposalParties returns who made a proposal, for whom, and the item it
// is about (empty for a new item).
func (tx *Tx) ProposalParties(ctx context.Context, id string) (proposer, onBehalfOf, itemID string, err error) {
	err = tx.tx.QueryRow(ctx, `SELECT proposer_actor_id::text, on_behalf_of_actor_id::text, coalesce(item_id::text, '') FROM proposals WHERE id = $1`, id).
		Scan(&proposer, &onBehalfOf, &itemID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", "", ErrNotFound
	}
	if err != nil {
		return "", "", "", fmt.Errorf("store: read proposal: %w", err)
	}
	return proposer, onBehalfOf, itemID, nil
}

// inbox returns the conditions that select the viewer's notifications
// that are shown now: theirs, not archived, not snoozed past now, younger
// than the retention, and about an event they may still see. n is the
// notifications alias, e the events.
func (q *visibility) inbox(n, e string) string {
	return n + `.recipient_actor_id = ` + q.arg(q.v.ActorID) + `::uuid
		AND ` + n + `.archived_at IS NULL
		AND (` + n + `.snoozed_until IS NULL OR ` + n + `.snoozed_until <= ` + q.arg(q.v.Now) + `)
		AND ` + n + `.created_at > ` + q.arg(q.v.Now.Add(-NotificationRetention)) + `
		AND ` + q.eventVisible(e)
}

// ListNotifications returns up to limit of the viewer's notifications,
// newest first, after the cursor. A viewer acting for someone else has
// none.
func (db *DB) ListNotifications(ctx context.Context, v Viewer, unread bool, after *NotificationCursor, limit int) ([]Notification, error) {
	if v.ActorID == "" || v.principal() != v.ActorID {
		return nil, nil
	}
	q := newVisibility(v)
	where := []string{q.inbox("n", "e")}
	if unread {
		where = append(where, "n.read_at IS NULL")
	}
	if after != nil {
		where = append(where, "(n.created_at, n.id) < ("+q.arg(after.CreatedAt)+", "+q.arg(after.ID)+"::uuid)")
	}
	rows, err := db.pool.Query(ctx, `SELECT n.id::text, n.recipient_actor_id::text, n.reason, n.event_seq, coalesce(n.item_id::text, ''),
			n.created_at, n.read_at, `+eventColumns+`
		FROM notifications n JOIN events e ON e.seq = n.event_seq
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY n.created_at DESC, n.id DESC LIMIT `+q.arg(limit), q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list notifications: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Notification, error) {
		var n Notification
		var rest eventRow
		if err := r.Scan(append([]any{&n.ID, &n.RecipientID, &n.Reason, &n.EventSeq, &n.ItemID, &n.CreatedAt, &n.ReadAt}, rest.targets()...)...); err != nil {
			return n, err
		}
		n.Event = rest.event()
		return n, nil
	})
	if err != nil {
		return nil, fmt.Errorf("store: list notifications: %w", err)
	}
	return out, nil
}

// CountUnreadNotifications counts the viewer's unread notifications that
// ListNotifications would show.
func (db *DB) CountUnreadNotifications(ctx context.Context, v Viewer) (int, error) {
	if v.ActorID == "" || v.principal() != v.ActorID {
		return 0, nil
	}
	q := newVisibility(v)
	var count int
	err := db.pool.QueryRow(ctx, `SELECT count(*) FROM notifications n JOIN events e ON e.seq = n.event_seq
		WHERE n.read_at IS NULL AND `+q.inbox("n", "e"), q.args...).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("store: count notifications: %w", err)
	}
	return count, nil
}

// MarkNotificationsRead marks the actor's unread notifications with the
// given ids, or else those created at or before upTo, as read at at. It
// returns the ids it changed, oldest first.
func (tx *Tx) MarkNotificationsRead(ctx context.Context, actorID string, ids []string, upTo *time.Time, at time.Time) ([]string, error) {
	cond := "id = ANY($2::uuid[])"
	var arg any = ids
	if ids == nil {
		// Everything up to a time skips notifications still snoozed.
		cond, arg = "created_at <= $2 AND (snoozed_until IS NULL OR snoozed_until <= $3)", upTo
	}
	rows, err := tx.tx.Query(ctx, `WITH changed AS (
			UPDATE notifications SET read_at = $3 WHERE recipient_actor_id = $1 AND read_at IS NULL AND `+cond+`
			RETURNING id, created_at)
		SELECT id::text FROM changed ORDER BY created_at, id`, actorID, arg, at)
	if err != nil {
		return nil, fmt.Errorf("store: mark notifications read: %w", err)
	}
	changed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: mark notifications read: %w", err)
	}
	return changed, nil
}

// MarkNotificationsUnread clears read_at on the person's notifications
// among ids that are read, and returns the ids it changed, oldest first.
func (tx *Tx) MarkNotificationsUnread(ctx context.Context, actorID string, ids []string) ([]string, error) {
	rows, err := tx.tx.Query(ctx, `WITH changed AS (
			UPDATE notifications SET read_at = NULL
			WHERE recipient_actor_id = $1 AND read_at IS NOT NULL AND id = ANY($2::uuid[])
			RETURNING id, created_at)
		SELECT id::text FROM changed ORDER BY created_at, id`, actorID, ids)
	if err != nil {
		return nil, fmt.Errorf("store: mark notifications unread: %w", err)
	}
	changed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: mark notifications unread: %w", err)
	}
	return changed, nil
}

// SetNotificationsArchived archives (at non-nil) or restores (at nil) the
// person's notifications among ids that are not already in that state, and
// returns the ids it changed, oldest first.
func (tx *Tx) SetNotificationsArchived(ctx context.Context, actorID string, ids []string, at *time.Time) ([]string, error) {
	state := "archived_at IS NULL"
	if at == nil {
		state = "archived_at IS NOT NULL"
	}
	rows, err := tx.tx.Query(ctx, `WITH changed AS (
			UPDATE notifications SET archived_at = $3
			WHERE recipient_actor_id = $1 AND `+state+` AND id = ANY($2::uuid[])
			RETURNING id, created_at)
		SELECT id::text FROM changed ORDER BY created_at, id`, actorID, ids, at)
	if err != nil {
		return nil, fmt.Errorf("store: archive notifications: %w", err)
	}
	changed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: archive notifications: %w", err)
	}
	return changed, nil
}

// SnoozeNotifications sets snoozed_until to until and clears read_at on the
// person's notifications among ids, and returns the ids it changed, oldest
// first. A notification already snoozed until that time is left alone.
func (tx *Tx) SnoozeNotifications(ctx context.Context, actorID string, ids []string, until time.Time) ([]string, error) {
	rows, err := tx.tx.Query(ctx, `WITH changed AS (
			UPDATE notifications SET snoozed_until = $3, read_at = NULL
			WHERE recipient_actor_id = $1 AND id = ANY($2::uuid[])
				AND (snoozed_until IS DISTINCT FROM $3 OR read_at IS NOT NULL)
			RETURNING id, created_at)
		SELECT id::text FROM changed ORDER BY created_at, id`, actorID, ids, until)
	if err != nil {
		return nil, fmt.Errorf("store: snooze notifications: %w", err)
	}
	changed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: snooze notifications: %w", err)
	}
	return changed, nil
}

// UnsnoozeNotifications clears snoozed_until on the person's notifications
// among ids that are snoozed past now, and returns the ids it changed,
// oldest first.
func (tx *Tx) UnsnoozeNotifications(ctx context.Context, actorID string, ids []string, now time.Time) ([]string, error) {
	rows, err := tx.tx.Query(ctx, `WITH changed AS (
			UPDATE notifications SET snoozed_until = NULL
			WHERE recipient_actor_id = $1 AND snoozed_until > $3 AND id = ANY($2::uuid[])
			RETURNING id, created_at)
		SELECT id::text FROM changed ORDER BY created_at, id`, actorID, ids, now)
	if err != nil {
		return nil, fmt.Errorf("store: unsnooze notifications: %w", err)
	}
	changed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: unsnooze notifications: %w", err)
	}
	return changed, nil
}

// NotificationReasons lists every notification reason, in the order of
// specs/notifications.md.
var NotificationReasons = []string{"mentioned", "assigned", "review_requested", "proposal_decided", "replied", "commented", "status_changed",
	"due_soon", "overdue", "project_update_posted", "change_set_waiting", "change_set_decided"}

// defaultPush is whether a reason is pushed when the person never chose
// (specs/notifications.md, Push delivery).
var defaultPush = map[string]bool{"mentioned": true, "assigned": true, "review_requested": true, "replied": true,
	"due_soon": true, "overdue": true, "change_set_waiting": true, "change_set_decided": true}

// defaultEmail is whether a reason is emailed when the person never chose
// (specs/notifications.md, Email delivery).
var defaultEmail = map[string]bool{"mentioned": true, "assigned": true, "review_requested": true, "replied": true,
	"overdue": true, "change_set_waiting": true}

// PushPreferences returns, for every reason, whether the person wants it
// pushed.
func (db *DB) PushPreferences(ctx context.Context, actorID string) (map[string]bool, error) {
	push, _, err := notificationPreferences(ctx, db.pool, actorID)
	return push, err
}

// EmailPreferences returns, for every reason, whether the person wants it
// emailed.
func (db *DB) EmailPreferences(ctx context.Context, actorID string) (map[string]bool, error) {
	_, email, err := notificationPreferences(ctx, db.pool, actorID)
	return email, err
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// notificationPreferences returns the push and the email setting for
// every reason, with the defaults where the person never chose.
func notificationPreferences(ctx context.Context, q querier, actorID string) (push, email map[string]bool, err error) {
	push, email = map[string]bool{}, map[string]bool{}
	for _, r := range NotificationReasons {
		push[r] = defaultPush[r]
		email[r] = defaultEmail[r]
	}
	rows, err := q.Query(ctx, `SELECT reason, push, email FROM notification_preferences WHERE actor_id = $1`, actorID)
	if err != nil {
		return nil, nil, fmt.Errorf("store: read notification preferences: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var reason string
		var p bool
		var e *bool
		if err := rows.Scan(&reason, &p, &e); err != nil {
			return nil, nil, fmt.Errorf("store: read notification preferences: %w", err)
		}
		push[reason] = p
		if e != nil {
			email[reason] = *e
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("store: read notification preferences: %w", err)
	}
	return push, email, nil
}

// SetPushPreferences stores the given choices and returns the full set
// after the change, and whether anything changed.
func (tx *Tx) SetPushPreferences(ctx context.Context, actorID string, push map[string]bool, at time.Time) (map[string]bool, bool, error) {
	before, _, err := notificationPreferences(ctx, tx.tx, actorID)
	if err != nil {
		return nil, false, err
	}
	changed := false
	for reason, on := range push {
		if before[reason] != on {
			changed = true
		}
		_, err := tx.tx.Exec(ctx, `INSERT INTO notification_preferences (actor_id, reason, push, updated_at) VALUES ($1, $2, $3, $4)
			ON CONFLICT (actor_id, reason) DO UPDATE SET push = excluded.push, updated_at = excluded.updated_at`, actorID, reason, on, at)
		if err != nil {
			return nil, false, fmt.Errorf("store: set notification preferences: %w", err)
		}
		before[reason] = on
	}
	return before, changed, nil
}

// SetEmailPreferences stores the given email choices and returns the
// full email setting after the change, and whether anything changed.
func (tx *Tx) SetEmailPreferences(ctx context.Context, actorID string, email map[string]bool, at time.Time) (map[string]bool, bool, error) {
	_, before, err := notificationPreferences(ctx, tx.tx, actorID)
	if err != nil {
		return nil, false, err
	}
	changed := false
	for reason, on := range email {
		if before[reason] != on {
			changed = true
		}
		_, err := tx.tx.Exec(ctx, `INSERT INTO notification_preferences (actor_id, reason, push, email, updated_at) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (actor_id, reason) DO UPDATE SET email = excluded.email, updated_at = excluded.updated_at`,
			actorID, reason, defaultPush[reason], on, at)
		if err != nil {
			return nil, false, fmt.Errorf("store: set notification preferences: %w", err)
		}
		before[reason] = on
	}
	return before, changed, nil
}

// PushPausedUntil returns until when the person has paused all pushes, or
// nil when pushes are not paused at now.
func (db *DB) PushPausedUntil(ctx context.Context, actorID string, now time.Time) (*time.Time, error) {
	return pushPausedUntil(ctx, db.pool, actorID, now)
}

// PushPausedUntil is DB.PushPausedUntil inside the transaction.
func (tx *Tx) PushPausedUntil(ctx context.Context, actorID string, now time.Time) (*time.Time, error) {
	return pushPausedUntil(ctx, tx.tx, actorID, now)
}

func pushPausedUntil(ctx context.Context, q querier, actorID string, now time.Time) (*time.Time, error) {
	rows, err := q.Query(ctx, `SELECT paused_until FROM notification_push_pauses WHERE actor_id = $1 AND paused_until > $2`, actorID, now)
	if err != nil {
		return nil, fmt.Errorf("store: read push pause: %w", err)
	}
	until, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
	if err != nil {
		return nil, fmt.Errorf("store: read push pause: %w", err)
	}
	if len(until) == 0 {
		return nil, nil
	}
	t := until[0].UTC()
	return &t, nil
}

// SetPushPause pauses all pushes to the person's devices until the given
// time, or resumes them when it is nil or not after at. It returns the
// pause after the change, and whether it changed.
func (tx *Tx) SetPushPause(ctx context.Context, actorID string, until *time.Time, at time.Time) (*time.Time, bool, error) {
	before, err := pushPausedUntil(ctx, tx.tx, actorID, at)
	if err != nil {
		return nil, false, err
	}
	if until == nil || !until.After(at) {
		if _, err := tx.tx.Exec(ctx, `DELETE FROM notification_push_pauses WHERE actor_id = $1`, actorID); err != nil {
			return nil, false, fmt.Errorf("store: resume pushes: %w", err)
		}
		return nil, before != nil, nil
	}
	after := until.UTC()
	if _, err := tx.tx.Exec(ctx, `INSERT INTO notification_push_pauses (actor_id, paused_until, updated_at) VALUES ($1, $2, $3)
		ON CONFLICT (actor_id) DO UPDATE SET paused_until = excluded.paused_until, updated_at = excluded.updated_at`, actorID, after, at); err != nil {
		return nil, false, fmt.Errorf("store: pause pushes: %w", err)
	}
	return &after, before == nil || !before.Equal(after), nil
}

// QuietHours is a person's daily window without pushes, as stored: times
// of day as "HH:MM" and an IANA time zone name.
type QuietHours struct {
	Start    string `json:"start"`
	End      string `json:"end"`
	TimeZone string `json:"time_zone"`
}

// PushQuietHours returns the person's quiet hours, or nil when they have
// none.
func (db *DB) PushQuietHours(ctx context.Context, actorID string) (*QuietHours, error) {
	return pushQuietHours(ctx, db.pool, actorID)
}

// PushQuietHours is DB.PushQuietHours inside the transaction.
func (tx *Tx) PushQuietHours(ctx context.Context, actorID string) (*QuietHours, error) {
	return pushQuietHours(ctx, tx.tx, actorID)
}

func pushQuietHours(ctx context.Context, q querier, actorID string) (*QuietHours, error) {
	rows, err := q.Query(ctx, `SELECT starts_at, ends_at, time_zone FROM notification_quiet_hours WHERE actor_id = $1`, actorID)
	if err != nil {
		return nil, fmt.Errorf("store: read quiet hours: %w", err)
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[QuietHours])
	if err != nil {
		return nil, fmt.Errorf("store: read quiet hours: %w", err)
	}
	if len(found) == 0 {
		return nil, nil
	}
	return &found[0], nil
}

// SetPushQuietHours stores the person's quiet hours, or removes them when
// hours is nil, and reports whether they changed.
func (tx *Tx) SetPushQuietHours(ctx context.Context, actorID string, hours *QuietHours, at time.Time) (bool, error) {
	before, err := pushQuietHours(ctx, tx.tx, actorID)
	if err != nil {
		return false, err
	}
	if hours == nil {
		if _, err := tx.tx.Exec(ctx, `DELETE FROM notification_quiet_hours WHERE actor_id = $1`, actorID); err != nil {
			return false, fmt.Errorf("store: remove quiet hours: %w", err)
		}
		return before != nil, nil
	}
	if _, err := tx.tx.Exec(ctx, `INSERT INTO notification_quiet_hours (actor_id, starts_at, ends_at, time_zone, updated_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (actor_id) DO UPDATE SET starts_at = excluded.starts_at, ends_at = excluded.ends_at, time_zone = excluded.time_zone, updated_at = excluded.updated_at`,
		actorID, hours.Start, hours.End, hours.TimeZone, at); err != nil {
		return false, fmt.Errorf("store: set quiet hours: %w", err)
	}
	return before == nil || *before != *hours, nil
}
