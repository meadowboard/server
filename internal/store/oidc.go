package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// OIDCProvider is an OIDC identity provider that people can sign in with.
type OIDCProvider struct {
	ID       string
	Name     string
	Issuer   string
	ClientID string
}

// UpsertDeploymentOIDCProvider stores a provider configured for the whole
// deployment, keyed by its issuer, and returns its id: p.ID for a new
// provider, the stored id otherwise. Its client secret stays in the
// deployment's configuration.
func (db *DB) UpsertDeploymentOIDCProvider(ctx context.Context, p OIDCProvider, at time.Time) (string, error) {
	var id string
	err := db.pool.QueryRow(ctx, `INSERT INTO oidc_providers (id, name, issuer, client_id, client_secret_ref, workspace_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'config', NULL, $5, $5)
		ON CONFLICT (issuer, workspace_id) DO UPDATE SET name = excluded.name, client_id = excluded.client_id,
			updated_at = excluded.updated_at, version = oidc_providers.version + 1
			WHERE oidc_providers.name <> excluded.name OR oidc_providers.client_id <> excluded.client_id
		RETURNING id::text`, p.ID, p.Name, p.Issuer, p.ClientID, at).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		// Unchanged: the update's condition was false.
		err = db.pool.QueryRow(ctx, `SELECT id::text FROM oidc_providers WHERE issuer = $1 AND workspace_id IS NULL`, p.Issuer).Scan(&id)
	}
	if err != nil {
		return "", fmt.Errorf("store: save oidc provider: %w", err)
	}
	return id, nil
}

// GetAccountByOIDCSubject returns the account that signs in with the
// provider's subject, and the credential's id, or ErrNotFound.
func (db *DB) GetAccountByOIDCSubject(ctx context.Context, providerID, subject string) (Account, string, error) {
	var a Account
	var credentialID string
	err := db.pool.QueryRow(ctx, `SELECT a.id::text, a.email::text, a.display_name, a.locale, c.id::text
		FROM account_credentials c JOIN accounts a ON a.id = c.account_id
		WHERE c.kind = 'oidc' AND c.oidc_provider_id = $1 AND c.oidc_subject = $2`, providerID, subject).
		Scan(&a.ID, &a.Email, &a.DisplayName, &a.Locale, &credentialID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, "", ErrNotFound
	}
	if err != nil {
		return Account{}, "", fmt.Errorf("store: get account by oidc subject: %w", err)
	}
	return a, credentialID, nil
}

// OIDCCredential links an account to a provider's subject.
type OIDCCredential struct {
	ID         string
	AccountID  string
	ProviderID string
	Subject    string
	CreatedAt  time.Time
}

// AddOIDCCredential links an account to a provider's subject and records
// it, or returns ErrDuplicate when the subject is linked already.
// sessionID is empty when the link is made by signing in.
func (db *DB) AddOIDCCredential(ctx context.Context, c OIDCCredential, workspaceID, sessionID, auditID string) error {
	return db.InTx(ctx, func(tx *Tx) error {
		_, err := tx.tx.Exec(ctx, `INSERT INTO account_credentials (id, account_id, kind, oidc_provider_id, oidc_subject, created_at)
			VALUES ($1, $2, 'oidc', $3, $4, $5)`, c.ID, c.AccountID, c.ProviderID, c.Subject, c.CreatedAt)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrDuplicate
		}
		if err != nil {
			return fmt.Errorf("store: add oidc credential: %w", err)
		}
		var session *string
		if sessionID != "" {
			session = &sessionID
		}
		_, err = tx.tx.Exec(ctx, `INSERT INTO account_audit (id, account_id, workspace_id, kind, method, session_id, credential_id, created_at)
			VALUES ($1, $2, $3, 'oidc_linked', 'oidc', $4, $5, $6)`, auditID, c.AccountID, workspaceID, session, c.ID, c.CreatedAt)
		if err != nil {
			return fmt.Errorf("store: write account audit: %w", err)
		}
		return nil
	})
}

// UseOIDCCredential records a sign-in with an OIDC credential.
func (db *DB) UseOIDCCredential(ctx context.Context, id string, at time.Time) error {
	if _, err := db.pool.Exec(ctx, `UPDATE account_credentials SET last_used_at = $2 WHERE id = $1 AND kind = 'oidc'`, id, at); err != nil {
		return fmt.Errorf("store: use oidc credential: %w", err)
	}
	return nil
}
