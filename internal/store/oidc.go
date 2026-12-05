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

// ErrLimitReached is returned when a workspace already has as many of
// something as it may.
var ErrLimitReached = errors.New("store: limit reached")

// OIDC client secret references that aren't sealed secrets.
const (
	OIDCSecretInConfig = "config" // a deployment provider's, kept in MB_OIDC_PROVIDERS
	OIDCSecretNone     = "none"   // a public client
)

// StoredOIDCProvider is a provider as stored: deployment-wide when
// WorkspaceID is nil.
type StoredOIDCProvider struct {
	OIDCProvider
	WorkspaceID *string
	// SecretRef is OIDCSecretInConfig, OIDCSecretNone or a sealed secret.
	SecretRef string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// OIDCProviderChange is who changes a workspace's provider, and when, for
// its audit record.
type OIDCProviderChange struct {
	AuditID       string
	ActorID       string
	OnBehalfOfID  *string
	SecretChanged bool
	At            time.Time
}

const oidcProviderColumns = `id::text, name, issuer, client_id, workspace_id::text, client_secret_ref, created_at, updated_at`

func scanOIDCProvider(row pgx.Row) (StoredOIDCProvider, error) {
	var p StoredOIDCProvider
	err := row.Scan(&p.ID, &p.Name, &p.Issuer, &p.ClientID, &p.WorkspaceID, &p.SecretRef, &p.CreatedAt, &p.UpdatedAt)
	return p, err
}

// ListOIDCProviders returns the providers people can use on a workspace:
// the deployment's and the workspace's own, sorted by name.
func (db *DB) ListOIDCProviders(ctx context.Context, workspaceID string) ([]StoredOIDCProvider, error) {
	rows, err := db.pool.Query(ctx, `SELECT `+oidcProviderColumns+` FROM oidc_providers
		WHERE workspace_id IS NULL OR workspace_id = $1 ORDER BY name, id`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("store: list oidc providers: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (StoredOIDCProvider, error) { return scanOIDCProvider(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list oidc providers: %w", err)
	}
	return out, nil
}

// GetOIDCProvider returns a provider by id, of any workspace, or
// ErrNotFound.
func (db *DB) GetOIDCProvider(ctx context.Context, id string) (StoredOIDCProvider, error) {
	p, err := scanOIDCProvider(db.pool.QueryRow(ctx, `SELECT `+oidcProviderColumns+` FROM oidc_providers WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredOIDCProvider{}, ErrNotFound
	}
	if err != nil {
		return StoredOIDCProvider{}, fmt.Errorf("store: get oidc provider: %w", err)
	}
	return p, nil
}

// lockWorkspaceProviders serialises changes to a workspace's providers and
// reports whether another provider the workspace can use has the issuer.
func lockWorkspaceProviders(ctx context.Context, tx pgx.Tx, workspaceID, issuer, exceptID string) (taken bool, count int, err error) {
	var one int
	if err := tx.QueryRow(ctx, `SELECT 1 FROM workspaces WHERE id = $1 FOR UPDATE`, workspaceID).Scan(&one); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, 0, ErrNotFound
		}
		return false, 0, err
	}
	err = tx.QueryRow(ctx, `SELECT
			EXISTS (SELECT 1 FROM oidc_providers WHERE (workspace_id IS NULL OR workspace_id = $1) AND issuer = $2 AND id::text <> $3),
			(SELECT count(*) FROM oidc_providers WHERE workspace_id = $1)`, workspaceID, issuer, exceptID).Scan(&taken, &count)
	return taken, count, err
}

func insertOIDCProviderAudit(ctx context.Context, tx pgx.Tx, kind string, p StoredOIDCProvider, c OIDCProviderChange) error {
	_, err := tx.Exec(ctx, `INSERT INTO oidc_provider_audit (id, workspace_id, provider_id, kind, actor_id, on_behalf_of_id, name, issuer, client_id, secret_changed, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`, c.AuditID, *p.WorkspaceID, p.ID, kind, c.ActorID, c.OnBehalfOfID,
		p.Name, p.Issuer, p.ClientID, c.SecretChanged, c.At)
	if err != nil {
		return fmt.Errorf("store: write oidc provider audit: %w", err)
	}
	return nil
}

// AddWorkspaceOIDCProvider stores a workspace's own provider and its audit
// record. It returns ErrDuplicate when the workspace can already use a
// provider with the issuer, and ErrLimitReached when it has limit
// providers of its own.
func (db *DB) AddWorkspaceOIDCProvider(ctx context.Context, p StoredOIDCProvider, limit int, c OIDCProviderChange) (StoredOIDCProvider, error) {
	if p.WorkspaceID == nil {
		return StoredOIDCProvider{}, errors.New("store: a workspace provider needs its workspace")
	}
	p.CreatedAt, p.UpdatedAt = c.At, c.At
	err := db.InTx(ctx, func(tx *Tx) error {
		taken, count, err := lockWorkspaceProviders(ctx, tx.tx, *p.WorkspaceID, p.Issuer, p.ID)
		switch {
		case err != nil:
			return err
		case taken:
			return ErrDuplicate
		case count >= limit:
			return ErrLimitReached
		}
		if _, err := tx.tx.Exec(ctx, `INSERT INTO oidc_providers (id, name, issuer, client_id, client_secret_ref, workspace_id, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`, p.ID, p.Name, p.Issuer, p.ClientID, p.SecretRef, *p.WorkspaceID, c.At); err != nil {
			if isUniqueViolation(err) {
				return ErrDuplicate
			}
			return fmt.Errorf("store: add oidc provider: %w", err)
		}
		return insertOIDCProviderAudit(ctx, tx.tx, "added", p, c)
	})
	if err != nil {
		return StoredOIDCProvider{}, err
	}
	return p, nil
}

// UpdateWorkspaceOIDCProvider replaces a workspace's own provider and
// writes its audit record. It returns ErrNotFound when the workspace has
// no provider with p.ID, and ErrDuplicate when another provider the
// workspace can use has the issuer.
func (db *DB) UpdateWorkspaceOIDCProvider(ctx context.Context, p StoredOIDCProvider, c OIDCProviderChange) (StoredOIDCProvider, error) {
	if p.WorkspaceID == nil {
		return StoredOIDCProvider{}, ErrNotFound
	}
	var out StoredOIDCProvider
	err := db.InTx(ctx, func(tx *Tx) error {
		taken, _, err := lockWorkspaceProviders(ctx, tx.tx, *p.WorkspaceID, p.Issuer, p.ID)
		if err != nil {
			return err
		}
		out, err = scanOIDCProvider(tx.tx.QueryRow(ctx, `UPDATE oidc_providers SET name = $3, issuer = $4, client_id = $5, client_secret_ref = $6,
				updated_at = $7, version = version + 1
			WHERE id = $1 AND workspace_id = $2 RETURNING `+oidcProviderColumns, p.ID, *p.WorkspaceID, p.Name, p.Issuer, p.ClientID, p.SecretRef, c.At))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if taken || isUniqueViolation(err) {
			return ErrDuplicate
		}
		if err != nil {
			return fmt.Errorf("store: update oidc provider: %w", err)
		}
		return insertOIDCProviderAudit(ctx, tx.tx, "updated", out, c)
	})
	if err != nil {
		return StoredOIDCProvider{}, err
	}
	return out, nil
}

// RemoveWorkspaceOIDCProvider deletes a workspace's own provider, with
// every account's link to it, and writes its audit record. It returns
// ErrNotFound when the workspace has no provider with the id.
func (db *DB) RemoveWorkspaceOIDCProvider(ctx context.Context, workspaceID, id string, c OIDCProviderChange) error {
	return db.InTx(ctx, func(tx *Tx) error {
		p, err := scanOIDCProvider(tx.tx.QueryRow(ctx, `DELETE FROM oidc_providers WHERE id::text = $1 AND workspace_id = $2 RETURNING `+oidcProviderColumns,
			id, workspaceID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("store: remove oidc provider: %w", err)
		}
		return insertOIDCProviderAudit(ctx, tx.tx, "removed", p, c)
	})
}
