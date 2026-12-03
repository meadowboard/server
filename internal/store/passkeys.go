package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Passkey is a WebAuthn credential of an account. Record is the full
// credential record as JSON; CredentialID and SignCount are kept apart
// for lookups and the signature counter.
type Passkey struct {
	ID           string
	AccountID    string
	Name         string
	CredentialID []byte
	PublicKey    []byte
	SignCount    uint32
	Record       []byte
	CreatedAt    time.Time
	LastUsedAt   *time.Time
}

// AuthChallenge is a WebAuthn ceremony in progress.
type AuthChallenge struct {
	ID          string
	Kind        string // passkey_assertion or passkey_registration
	WorkspaceID string
	AccountID   *string
	SessionID   *string
	State       []byte
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

// ErrDuplicate is returned when a unique value, such as a passkey's
// credential id, is already stored.
var ErrDuplicate = errors.New("store: duplicate")

// WebAuthnUserHandle returns the account's WebAuthn user handle, setting
// it to handle first if the account has none.
func (db *DB) WebAuthnUserHandle(ctx context.Context, accountID string, handle []byte) ([]byte, error) {
	var out []byte
	err := db.pool.QueryRow(ctx, `UPDATE accounts SET webauthn_user_handle = coalesce(webauthn_user_handle, $2)
		WHERE id = $1 RETURNING webauthn_user_handle`, accountID, handle).Scan(&out)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: webauthn user handle: %w", err)
	}
	return out, nil
}

// GetAccountByWebAuthnHandle returns the account with the user handle, or
// ErrNotFound.
func (db *DB) GetAccountByWebAuthnHandle(ctx context.Context, handle []byte) (Account, error) {
	var a Account
	err := db.pool.QueryRow(ctx, `SELECT id::text, email::text, display_name, locale FROM accounts WHERE webauthn_user_handle = $1`, handle).
		Scan(&a.ID, &a.Email, &a.DisplayName, &a.Locale)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	if err != nil {
		return Account{}, fmt.Errorf("store: get account by webauthn handle: %w", err)
	}
	return a, nil
}

// SaveAuthChallenge stores a ceremony in progress.
func (db *DB) SaveAuthChallenge(ctx context.Context, c AuthChallenge) error {
	_, err := db.pool.Exec(ctx, `INSERT INTO auth_challenges (id, kind, workspace_id, account_id, session_id, state, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, c.ID, c.Kind, c.WorkspaceID, c.AccountID, c.SessionID, c.State, c.CreatedAt, c.ExpiresAt)
	if err != nil {
		return fmt.Errorf("store: save auth challenge: %w", err)
	}
	return nil
}

// UseAuthChallenge uses up an unexpired challenge of the kind and
// workspace and returns it, or returns ErrNotFound. A challenge can be
// used once, whether the ceremony then succeeds or not.
func (db *DB) UseAuthChallenge(ctx context.Context, id, kind, workspaceID string, now time.Time) (AuthChallenge, error) {
	var c AuthChallenge
	err := db.pool.QueryRow(ctx, `UPDATE auth_challenges SET used_at = $4
		WHERE id = $1 AND kind = $2 AND workspace_id = $3 AND used_at IS NULL AND expires_at > $4
		RETURNING id::text, kind, workspace_id::text, account_id::text, session_id::text, state, created_at, expires_at`,
		id, kind, workspaceID, now).Scan(&c.ID, &c.Kind, &c.WorkspaceID, &c.AccountID, &c.SessionID, &c.State, &c.CreatedAt, &c.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AuthChallenge{}, ErrNotFound
	}
	if err != nil {
		return AuthChallenge{}, fmt.Errorf("store: use auth challenge: %w", err)
	}
	return c, nil
}

// DeleteExpiredAuthChallenges deletes challenges that expired before the
// given time.
func (db *DB) DeleteExpiredAuthChallenges(ctx context.Context, before time.Time) (int64, error) {
	tag, err := db.pool.Exec(ctx, `DELETE FROM auth_challenges WHERE expires_at < $1`, before)
	if err != nil {
		return 0, fmt.Errorf("store: delete expired auth challenges: %w", err)
	}
	return tag.RowsAffected(), nil
}

// webauthnRecordColumns are the columns scanPasskey reads.
const webauthnRecordColumns = `id::text, account_id::text, name, passkey_credential_id, passkey_public_key, passkey_sign_count, passkey_record, created_at, last_used_at`

func scanPasskey(r pgx.CollectableRow) (Passkey, error) {
	var p Passkey
	var count int64
	err := r.Scan(&p.ID, &p.AccountID, &p.Name, &p.CredentialID, &p.PublicKey, &count, &p.Record, &p.CreatedAt, &p.LastUsedAt)
	p.SignCount = uint32(min(max(count, 0), int64(^uint32(0))))
	return p, err
}

// ListPasskeys returns an account's passkeys, oldest first.
func (db *DB) ListPasskeys(ctx context.Context, accountID string) ([]Passkey, error) {
	rows, err := db.pool.Query(ctx, `SELECT `+webauthnRecordColumns+` FROM account_credentials
		WHERE account_id = $1 AND kind = 'passkey' ORDER BY created_at, id`, accountID)
	if err != nil {
		return nil, fmt.Errorf("store: list passkeys: %w", err)
	}
	list, err := pgx.CollectRows(rows, scanPasskey)
	if err != nil {
		return nil, fmt.Errorf("store: list passkeys: %w", err)
	}
	return list, nil
}

// AddPasskey stores a new passkey and records it in the account's audit
// log. A credential id that is already stored returns ErrDuplicate.
func (db *DB) AddPasskey(ctx context.Context, p Passkey, workspaceID, sessionID, auditID string) error {
	return db.InTx(ctx, func(tx *Tx) error {
		_, err := tx.tx.Exec(ctx, `INSERT INTO account_credentials (id, account_id, kind, name, passkey_credential_id, passkey_public_key,
			passkey_sign_count, passkey_record, created_at) VALUES ($1, $2, 'passkey', $3, $4, $5, $6, $7, $8)`,
			p.ID, p.AccountID, p.Name, p.CredentialID, p.PublicKey, int64(p.SignCount), p.Record, p.CreatedAt)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrDuplicate
		}
		if err != nil {
			return fmt.Errorf("store: add passkey: %w", err)
		}
		return credentialAudit(ctx, tx, auditID, p.AccountID, workspaceID, "passkey_added", sessionID, p.ID, p.CreatedAt)
	})
}

// UsePasskey records a sign-in with a passkey: its new signature counter
// and credential record.
func (db *DB) UsePasskey(ctx context.Context, id string, signCount uint32, record []byte, at time.Time) error {
	_, err := db.pool.Exec(ctx, `UPDATE account_credentials SET passkey_sign_count = $2, passkey_record = $3, last_used_at = $4
		WHERE id = $1 AND kind = 'passkey'`, id, int64(signCount), record, at)
	if err != nil {
		return fmt.Errorf("store: use passkey: %w", err)
	}
	return nil
}

// RemovePasskey deletes one of an account's passkeys and records it, or
// returns ErrNotFound.
func (db *DB) RemovePasskey(ctx context.Context, accountID, id, workspaceID, sessionID, auditID string, at time.Time) error {
	return db.InTx(ctx, func(tx *Tx) error {
		tag, err := tx.tx.Exec(ctx, `DELETE FROM account_credentials WHERE id = $1 AND account_id = $2 AND kind = 'passkey'`, id, accountID)
		if err != nil {
			return fmt.Errorf("store: remove passkey: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return credentialAudit(ctx, tx, auditID, accountID, workspaceID, "passkey_removed", sessionID, id, at)
	})
}

func credentialAudit(ctx context.Context, tx *Tx, id, accountID, workspaceID, kind, sessionID, credentialID string, at time.Time) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO account_audit (id, account_id, workspace_id, kind, method, session_id, credential_id, created_at)
		VALUES ($1, $2, $3, $4, 'passkey', $5, $6, $7)`, id, accountID, workspaceID, kind, sessionID, credentialID, at)
	if err != nil {
		return fmt.Errorf("store: write account audit: %w", err)
	}
	return nil
}
