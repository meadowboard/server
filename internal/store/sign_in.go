package store

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Account is a person's account in the control plane.
type Account struct {
	ID          string
	Email       string
	DisplayName string
	Locale      string
}

// GetAccountByEmail returns the account with the email address, compared
// case-insensitively, or ErrNotFound.
func (db *DB) GetAccountByEmail(ctx context.Context, email string) (Account, error) {
	var a Account
	err := db.pool.QueryRow(ctx, `SELECT id::text, email::text, display_name, locale FROM accounts WHERE email = $1::citext`, email).
		Scan(&a.ID, &a.Email, &a.DisplayName, &a.Locale)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	if err != nil {
		return Account{}, fmt.Errorf("store: get account: %w", err)
	}
	return a, nil
}

// GetAccount returns the account with the id, or ErrNotFound.
func (db *DB) GetAccount(ctx context.Context, id string) (Account, error) {
	var a Account
	err := db.pool.QueryRow(ctx, `SELECT id::text, email::text, display_name, locale FROM accounts WHERE id = $1`, id).
		Scan(&a.ID, &a.Email, &a.DisplayName, &a.Locale)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	if err != nil {
		return Account{}, fmt.Errorf("store: get account: %w", err)
	}
	return a, nil
}

// CountEmailCodesSince returns how many codes were sent to the address
// since the given time, in every workspace.
func (db *DB) CountEmailCodesSince(ctx context.Context, email string, since time.Time) (int, error) {
	var n int
	err := db.pool.QueryRow(ctx, `SELECT count(*) FROM email_codes WHERE email = $1::citext AND created_at >= $2`, email, since).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: count email codes: %w", err)
	}
	return n, nil
}

// EmailCode is a sign-in code sent by email.
type EmailCode struct {
	ID          string
	Email       string
	WorkspaceID string
	CodeHash    []byte
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

// SaveEmailCode stores a new code and invalidates the earlier unused ones
// for the same address and workspace.
func (db *DB) SaveEmailCode(ctx context.Context, c EmailCode) error {
	return db.InTx(ctx, func(tx *Tx) error {
		if _, err := tx.tx.Exec(ctx, `UPDATE email_codes SET used_at = $3 WHERE email = $1::citext AND workspace_id = $2 AND used_at IS NULL`,
			c.Email, c.WorkspaceID, c.CreatedAt); err != nil {
			return fmt.Errorf("store: replace email code: %w", err)
		}
		if _, err := tx.tx.Exec(ctx, `INSERT INTO email_codes (id, email, workspace_id, code_hash, created_at, expires_at) VALUES ($1, $2, $3, $4, $5, $6)`,
			c.ID, c.Email, c.WorkspaceID, c.CodeHash, c.CreatedAt, c.ExpiresAt); err != nil {
			return fmt.Errorf("store: save email code: %w", err)
		}
		return nil
	})
}

// EmailCodeAttempts is how many wrong guesses a code allows.
const EmailCodeAttempts = 5

// UseEmailCode checks a code for an address and workspace. A match uses
// the code up; a wrong guess counts against it. It reports only whether
// the code was right, never why not.
func (db *DB) UseEmailCode(ctx context.Context, email, workspaceID string, codeHash []byte, now time.Time) (bool, error) {
	ok := false
	err := db.InTx(ctx, func(tx *Tx) error {
		var id string
		var hash []byte
		var attempts int
		var expires time.Time
		err := tx.tx.QueryRow(ctx, `SELECT id::text, code_hash, attempts, expires_at FROM email_codes
			WHERE email = $1::citext AND workspace_id = $2 AND used_at IS NULL
			ORDER BY created_at DESC LIMIT 1 FOR UPDATE`, email, workspaceID).Scan(&id, &hash, &attempts, &expires)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("store: read email code: %w", err)
		}
		if !now.Before(expires) || attempts >= EmailCodeAttempts {
			return nil
		}
		if subtle.ConstantTimeCompare(hash, codeHash) != 1 {
			_, err := tx.tx.Exec(ctx, `UPDATE email_codes SET attempts = attempts + 1 WHERE id = $1`, id)
			return err
		}
		ok = true
		_, err = tx.tx.Exec(ctx, `UPDATE email_codes SET used_at = $2 WHERE id = $1`, id, now)
		return err
	})
	return ok, err
}

// Session lifetimes (specs/auth.md, Sessions).
const (
	SessionIdle    = 30 * 24 * time.Hour
	SessionMaximum = 90 * 24 * time.Hour
)

// Session is a signed-in browser on one workspace.
type Session struct {
	ID             string
	AccountID      string
	WorkspaceID    string
	CredentialKind string
	UserAgent      *string
	CreatedAt      time.Time
	LastSeenAt     time.Time
	ExpiresAt      time.Time // the absolute limit
}

// Expiry is when the session ends unless it is used before.
func (s Session) Expiry() time.Time {
	idle := s.LastSeenAt.Add(SessionIdle)
	if idle.Before(s.ExpiresAt) {
		return idle
	}
	return s.ExpiresAt
}

const sessionColumns = `id::text, account_id::text, workspace_id::text, credential_kind, user_agent, created_at, last_seen_at, expires_at`

func scanSession(r pgx.CollectableRow) (Session, error) {
	var s Session
	return s, r.Scan(&s.ID, &s.AccountID, &s.WorkspaceID, &s.CredentialKind, &s.UserAgent, &s.CreatedAt, &s.LastSeenAt, &s.ExpiresAt)
}

// CreateSession stores a session with the hash of its token, and records
// the sign-in in the account's audit log.
func (db *DB) CreateSession(ctx context.Context, s Session, tokenHash []byte, auditID string) error {
	return db.InTx(ctx, func(tx *Tx) error {
		if _, err := tx.tx.Exec(ctx, `INSERT INTO sessions (id, account_id, workspace_id, credential_kind, token_hash, user_agent, created_at, last_seen_at, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $7, $8)`, s.ID, s.AccountID, s.WorkspaceID, s.CredentialKind, tokenHash, s.UserAgent, s.CreatedAt, s.ExpiresAt); err != nil {
			return fmt.Errorf("store: create session: %w", err)
		}
		return audit(ctx, tx, auditID, s.AccountID, s.WorkspaceID, "sign_in", s.CredentialKind, s.ID, s.CreatedAt)
	})
}

func audit(ctx context.Context, tx *Tx, id, accountID, workspaceID, kind, method, sessionID string, at time.Time) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO account_audit (id, account_id, workspace_id, kind, method, session_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, id, accountID, workspaceID, kind, nullIfEmpty(method), sessionID, at)
	if err != nil {
		return fmt.Errorf("store: write account audit: %w", err)
	}
	return nil
}

// GetSessionByHash returns the live session with the token hash, or
// ErrNotFound for an unknown or expired one. Using it moves its idle
// expiry, at most once a minute.
func (db *DB) GetSessionByHash(ctx context.Context, tokenHash []byte, now time.Time) (Session, error) {
	rows, err := db.pool.Query(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE token_hash = $1 AND workspace_id IS NOT NULL`, tokenHash)
	if err != nil {
		return Session{}, fmt.Errorf("store: read session: %w", err)
	}
	s, err := pgx.CollectExactlyOneRow(rows, scanSession)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("store: read session: %w", err)
	}
	if !now.Before(s.Expiry()) {
		return Session{}, ErrNotFound
	}
	if now.Sub(s.LastSeenAt) >= time.Minute {
		if _, err := db.pool.Exec(ctx, `UPDATE sessions SET last_seen_at = $2 WHERE id = $1 AND last_seen_at < $2`, s.ID, now); err != nil {
			return Session{}, fmt.Errorf("store: touch session: %w", err)
		}
		s.LastSeenAt = now
	}
	return s, nil
}

// ListSessions returns an account's live sessions on a workspace, newest
// first.
func (db *DB) ListSessions(ctx context.Context, accountID, workspaceID string, now time.Time) ([]Session, error) {
	rows, err := db.pool.Query(ctx, `SELECT `+sessionColumns+` FROM sessions
		WHERE account_id = $1 AND workspace_id = $2 AND expires_at > $3 AND last_seen_at > $4
		ORDER BY created_at DESC, id`, accountID, workspaceID, now, now.Add(-SessionIdle))
	if err != nil {
		return nil, fmt.Errorf("store: list sessions: %w", err)
	}
	list, err := pgx.CollectRows(rows, scanSession)
	if err != nil {
		return nil, fmt.Errorf("store: list sessions: %w", err)
	}
	return list, nil
}

// EndAllSessions deletes every session of an account on a workspace and
// records each sign-out, with ids from newID. It returns how many ended.
func (db *DB) EndAllSessions(ctx context.Context, accountID, workspaceID string, newID func() string, at time.Time) (int, error) {
	var n int
	err := db.InTx(ctx, func(tx *Tx) error {
		rows, err := tx.tx.Query(ctx, `DELETE FROM sessions WHERE account_id = $1 AND workspace_id = $2 RETURNING id::text`, accountID, workspaceID)
		if err != nil {
			return fmt.Errorf("store: end all sessions: %w", err)
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return fmt.Errorf("store: end all sessions: %w", err)
		}
		for _, id := range ids {
			if err := audit(ctx, tx, newID(), accountID, workspaceID, "sign_out", "", id, at); err != nil {
				return err
			}
		}
		n = len(ids)
		return nil
	})
	return n, err
}

// EndSession deletes one of an account's sessions on a workspace and
// records the sign-out, or returns ErrNotFound.
func (db *DB) EndSession(ctx context.Context, accountID, workspaceID, sessionID, auditID string, at time.Time) error {
	return db.InTx(ctx, func(tx *Tx) error {
		tag, err := tx.tx.Exec(ctx, `DELETE FROM sessions WHERE id = $1 AND account_id = $2 AND workspace_id = $3`, sessionID, accountID, workspaceID)
		if err != nil {
			return fmt.Errorf("store: end session: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return audit(ctx, tx, auditID, accountID, workspaceID, "sign_out", "", sessionID, at)
	})
}
