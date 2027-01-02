package store

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Contacts sign in on support pages with their own codes and sessions
// (specs/support-pages.md). Both belong to an address, because a contact
// is created only with its first request.

// SupportIntake returns the intake with a key, whoever asks: support
// pages show it before anyone signs in. ErrNotFound when there is none.
func (db *DB) SupportIntake(ctx context.Context, key string) (Intake, error) {
	n, err := scanIntake(db.pool.QueryRow(ctx, `SELECT `+intakeColumns+` FROM intakes n WHERE n.key = $1`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return Intake{}, ErrNotFound
	}
	if err != nil {
		return Intake{}, fmt.Errorf("store: support intake: %w", err)
	}
	return n, nil
}

// AcceptsSubmissions reports whether any intake of the workspace accepts
// submissions.
func (db *DB) AcceptsSubmissions(ctx context.Context) (bool, error) {
	var ok bool
	if err := db.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM intakes WHERE accepting)`).Scan(&ok); err != nil {
		return false, fmt.Errorf("store: accepting intakes: %w", err)
	}
	return ok, nil
}

// ContactByEmail returns the contact with the address, or ErrNotFound.
func (db *DB) ContactByEmail(ctx context.Context, email string) (Contact, error) {
	return scanContact(db.pool.QueryRow(ctx, `SELECT `+contactColumns+` FROM contacts c JOIN actors a ON a.id = c.actor_id
		WHERE c.email = $1`, strings.ToLower(email)))
}

// ContactCodesSince counts the codes sent to an address, and to any
// address, since a time.
func (db *DB) ContactCodesSince(ctx context.Context, email string, since time.Time) (byEmail, all int, err error) {
	err = db.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE email = $1), count(*) FROM contact_email_codes WHERE created_at >= $2`,
		strings.ToLower(email), since).Scan(&byEmail, &all)
	if err != nil {
		return 0, 0, fmt.Errorf("store: count contact codes: %w", err)
	}
	return byEmail, all, nil
}

// ContactCode is a sign-in code sent to a contact's address.
type ContactCode struct {
	ID        string
	Email     string
	CodeHash  []byte
	CreatedAt time.Time
	ExpiresAt time.Time
}

// SaveContactCode stores a new code and invalidates the earlier unused
// ones for the same address.
func (db *DB) SaveContactCode(ctx context.Context, c ContactCode) error {
	email := strings.ToLower(c.Email)
	return db.InTx(ctx, func(tx *Tx) error {
		if _, err := tx.tx.Exec(ctx, `UPDATE contact_email_codes SET used_at = $2 WHERE email = $1 AND used_at IS NULL`, email, c.CreatedAt); err != nil {
			return fmt.Errorf("store: replace contact code: %w", err)
		}
		if _, err := tx.tx.Exec(ctx, `INSERT INTO contact_email_codes (id, email, code_hash, created_at, expires_at) VALUES ($1, $2, $3, $4, $5)`,
			c.ID, email, c.CodeHash, c.CreatedAt, c.ExpiresAt); err != nil {
			return fmt.Errorf("store: save contact code: %w", err)
		}
		return nil
	})
}

// UseContactCode checks a code for an address. A match uses the code up;
// a wrong guess counts against it. It reports only whether the code was
// right, never why not.
func (db *DB) UseContactCode(ctx context.Context, email string, codeHash []byte, now time.Time) (bool, error) {
	ok := false
	err := db.InTx(ctx, func(tx *Tx) error {
		var id string
		var hash []byte
		var attempts int
		var expires time.Time
		err := tx.tx.QueryRow(ctx, `SELECT id::text, code_hash, attempts, expires_at FROM contact_email_codes
			WHERE email = $1 AND used_at IS NULL ORDER BY created_at DESC LIMIT 1 FOR UPDATE`, strings.ToLower(email)).Scan(&id, &hash, &attempts, &expires)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("store: read contact code: %w", err)
		}
		if !now.Before(expires) || attempts >= EmailCodeAttempts {
			return nil
		}
		if subtle.ConstantTimeCompare(hash, codeHash) != 1 {
			_, err := tx.tx.Exec(ctx, `UPDATE contact_email_codes SET attempts = attempts + 1 WHERE id = $1`, id)
			return err
		}
		ok = true
		_, err = tx.tx.Exec(ctx, `UPDATE contact_email_codes SET used_at = $2 WHERE id = $1`, id, now)
		return err
	})
	return ok, err
}

// ContactSession is a contact's session on support pages.
type ContactSession struct {
	ID         string
	Email      string
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
}

// CreateContactSession stores a new session with its token's hash.
func (db *DB) CreateContactSession(ctx context.Context, s ContactSession, tokenHash []byte) error {
	_, err := db.pool.Exec(ctx, `INSERT INTO contact_sessions (id, email, token_hash, created_at, last_seen_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)`, s.ID, strings.ToLower(s.Email), tokenHash, s.CreatedAt, s.LastSeenAt, s.ExpiresAt)
	if err != nil {
		return fmt.Errorf("store: create contact session: %w", err)
	}
	return nil
}

// ContactSessionByHash returns the live session with a token's hash, and
// notes that it was used. ErrNotFound when there is none, or it expired.
func (db *DB) ContactSessionByHash(ctx context.Context, tokenHash []byte, now time.Time) (ContactSession, error) {
	var s ContactSession
	err := db.pool.QueryRow(ctx, `SELECT id::text, email, created_at, last_seen_at, expires_at FROM contact_sessions WHERE token_hash = $1`,
		tokenHash).Scan(&s.ID, &s.Email, &s.CreatedAt, &s.LastSeenAt, &s.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ContactSession{}, ErrNotFound
	}
	if err != nil {
		return ContactSession{}, fmt.Errorf("store: read contact session: %w", err)
	}
	if !now.Before(s.ExpiresAt) || !now.Before(s.LastSeenAt.Add(SessionIdle)) {
		return ContactSession{}, ErrNotFound
	}
	if now.Sub(s.LastSeenAt) >= time.Minute {
		if _, err := db.pool.Exec(ctx, `UPDATE contact_sessions SET last_seen_at = $2 WHERE id = $1 AND last_seen_at < $2`, s.ID, now); err != nil {
			return ContactSession{}, fmt.Errorf("store: touch contact session: %w", err)
		}
		s.LastSeenAt = now
	}
	return s, nil
}

// EndContactSession deletes a session.
func (db *DB) EndContactSession(ctx context.Context, id string) error {
	if _, err := db.pool.Exec(ctx, `DELETE FROM contact_sessions WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: end contact session: %w", err)
	}
	return nil
}

// DeleteExpiredContactSignIns deletes contacts' codes and sessions that
// expired before a time, and returns how many it deleted.
func (db *DB) DeleteExpiredContactSignIns(ctx context.Context, before time.Time) (int64, error) {
	codes, err := db.pool.Exec(ctx, `DELETE FROM contact_email_codes WHERE expires_at < $1`, before)
	if err != nil {
		return 0, fmt.Errorf("store: delete expired contact codes: %w", err)
	}
	sessions, err := db.pool.Exec(ctx, `DELETE FROM contact_sessions WHERE expires_at < $1 OR last_seen_at < $2`, before, before.Add(-SessionIdle))
	if err != nil {
		return 0, fmt.Errorf("store: delete expired contact sessions: %w", err)
	}
	return codes.RowsAffected() + sessions.RowsAffected(), nil
}

// EnsureContact returns the contact with c's address, creating it with
// c's id, name and locale when there is none.
func (db *DB) EnsureContact(ctx context.Context, c Contact, at time.Time) (Contact, error) {
	var out Contact
	err := db.InTx(ctx, func(tx *Tx) error {
		var err error
		out, err = tx.ContactForEmail(ctx, c, at)
		return err
	})
	return out, err
}

// LockIntakeForContact returns an intake and locks it until the
// transaction ends, or ErrNotFound. Contacts may write to any intake, so
// nothing else is checked.
func (tx *Tx) LockIntakeForContact(ctx context.Context, id string) (Intake, error) {
	n, err := scanIntake(tx.tx.QueryRow(ctx, `SELECT `+intakeColumns+` FROM intakes n WHERE n.id = $1 FOR UPDATE OF n`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Intake{}, ErrNotFound
	}
	if err != nil {
		return Intake{}, fmt.Errorf("store: lock intake: %w", err)
	}
	return n, nil
}

// LockContactRequest returns a request of a contact and locks it until
// the transaction ends, or ErrNotFound for anyone else's.
func (tx *Tx) LockContactRequest(ctx context.Context, contactID, id string) (Request, error) {
	r, err := scanRequest(tx.tx.QueryRow(ctx, `SELECT `+requestColumns+requestFrom+` WHERE r.id = $1 AND r.contact_actor_id = $2 FOR UPDATE OF r`, id, contactID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Request{}, ErrNotFound
	}
	if err != nil {
		return Request{}, fmt.Errorf("store: lock request: %w", err)
	}
	return r, nil
}

// ContactRequest is a request as its contact sees it.
type ContactRequest struct {
	ID            string
	Number        int64
	IntakeKey     string
	IntakeName    string
	ReplyName     string // the intake's reply_name: workspace or person
	Subject       string
	State         string
	ReceivedAt    time.Time
	LastMessageAt time.Time
}

// ContactMessage is a message as the request's contact sees it.
type ContactMessage struct {
	ID         string
	Direction  string
	AuthorName string // the author's display name
	BodyMD     string
	CreatedAt  time.Time
}

const contactRequestColumns = `r.id::text, r.number, n.key, n.name, n.reply_name, r.subject, r.state, r.received_at, r.last_message_at`

func scanContactRequest(row pgx.Row) (ContactRequest, error) {
	var r ContactRequest
	err := row.Scan(&r.ID, &r.Number, &r.IntakeKey, &r.IntakeName, &r.ReplyName, &r.Subject, &r.State, &r.ReceivedAt, &r.LastMessageAt)
	return r, err
}

// ListContactRequests returns up to limit of a contact's requests, newest
// first by received_at and then id.
func (db *DB) ListContactRequests(ctx context.Context, contactID string, after *RequestCursor, limit int) ([]ContactRequest, error) {
	args := []any{contactID, limit}
	where := "r.contact_actor_id = $1"
	if after != nil {
		args = append(args, after.ReceivedAt, after.ID)
		where += " AND (r.received_at, r.id) < ($3, $4::uuid)"
	}
	rows, err := db.pool.Query(ctx, `SELECT `+contactRequestColumns+` FROM requests r JOIN intakes n ON n.id = r.intake_id
		WHERE `+where+` ORDER BY r.received_at DESC, r.id DESC LIMIT $2`, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list contact requests: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ContactRequest, error) { return scanContactRequest(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list contact requests: %w", err)
	}
	return out, nil
}

// GetContactRequest returns a contact's request with its messages, oldest
// first, or ErrNotFound for anyone else's.
func (db *DB) GetContactRequest(ctx context.Context, contactID, id string) (ContactRequest, []ContactMessage, error) {
	r, err := scanContactRequest(db.pool.QueryRow(ctx, `SELECT `+contactRequestColumns+` FROM requests r JOIN intakes n ON n.id = r.intake_id
		WHERE r.id = $1 AND r.contact_actor_id = $2`, id, contactID))
	if errors.Is(err, pgx.ErrNoRows) {
		return ContactRequest{}, nil, ErrNotFound
	}
	if err != nil {
		return ContactRequest{}, nil, fmt.Errorf("store: get contact request: %w", err)
	}
	rows, err := db.pool.Query(ctx, `SELECT m.id::text, m.direction, a.display_name, m.body_md, m.created_at
		FROM request_messages m JOIN actors a ON a.id = m.author_actor_id WHERE m.request_id = $1 ORDER BY m.created_at, m.id`, id)
	if err != nil {
		return ContactRequest{}, nil, fmt.Errorf("store: get contact request: %w", err)
	}
	msgs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ContactMessage, error) {
		var m ContactMessage
		return m, row.Scan(&m.ID, &m.Direction, &m.AuthorName, &m.BodyMD, &m.CreatedAt)
	})
	if err != nil {
		return ContactRequest{}, nil, fmt.Errorf("store: get contact request: %w", err)
	}
	return r, msgs, nil
}
