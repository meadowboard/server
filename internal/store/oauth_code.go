package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// RegisterOAuthClient stores a dynamically registered public client
// (RFC 7591).
func (db *DB) RegisterOAuthClient(ctx context.Context, id, name string, redirectURIs []string, at time.Time) error {
	_, err := db.pool.Exec(ctx, `INSERT INTO oauth_clients (id, kind, name, redirect_uris, created_at) VALUES ($1, 'registered', $2, $3, $4)`,
		id, name, redirectURIs, at)
	if err != nil {
		return fmt.Errorf("store: register oauth client: %w", err)
	}
	return nil
}

// DeleteUnusedRegisteredClients deletes registered clients that were
// created and last used before the given time, and have no grant. It
// returns how many it deleted.
func (db *DB) DeleteUnusedRegisteredClients(ctx context.Context, before time.Time) (int64, error) {
	tag, err := db.pool.Exec(ctx, `DELETE FROM oauth_clients c WHERE c.kind = 'registered'
		AND coalesce(c.last_used_at, c.created_at) < $1
		AND NOT EXISTS (SELECT 1 FROM oauth_grants g WHERE g.client = c.id::text AND g.revoked_at IS NULL)
		AND NOT EXISTS (SELECT 1 FROM tokens t WHERE t.client_id = c.id)`, before)
	if err != nil {
		return 0, fmt.Errorf("store: delete unused clients: %w", err)
	}
	return tag.RowsAffected(), nil
}

// OAuthRequest is an authorization request waiting for a person's
// decision, and the code its approval issued.
type OAuthRequest struct {
	ID            string
	Client        string // an oauth_clients id or a metadata document URL
	RedirectURI   string
	CodeChallenge string
	State         *string
	Scopes        []string
	Resource      string
	CreatedAt     time.Time
	ExpiresAt     time.Time
	DecidedAt     *time.Time
	GrantID       *string
	CodeExpiresAt *time.Time
	CodeUsedAt    *time.Time
}

const oauthRequestColumns = `id::text, client, redirect_uri, code_challenge, state, scopes, resource, created_at, expires_at,
	decided_at, grant_id::text, code_expires_at, code_used_at`

func scanOAuthRequest(r pgx.CollectableRow) (OAuthRequest, error) {
	var q OAuthRequest
	return q, r.Scan(&q.ID, &q.Client, &q.RedirectURI, &q.CodeChallenge, &q.State, &q.Scopes, &q.Resource, &q.CreatedAt, &q.ExpiresAt,
		&q.DecidedAt, &q.GrantID, &q.CodeExpiresAt, &q.CodeUsedAt)
}

// InsertOAuthRequest stores a new authorization request.
func (db *DB) InsertOAuthRequest(ctx context.Context, q OAuthRequest) error {
	_, err := db.pool.Exec(ctx, `INSERT INTO oauth_requests (id, client, redirect_uri, code_challenge, state, scopes, resource, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		q.ID, q.Client, q.RedirectURI, q.CodeChallenge, q.State, q.Scopes, q.Resource, q.CreatedAt, q.ExpiresAt)
	if err != nil {
		return fmt.Errorf("store: insert oauth request: %w", err)
	}
	return nil
}

// GetOAuthRequest returns an authorization request, or ErrNotFound.
func (db *DB) GetOAuthRequest(ctx context.Context, id string) (OAuthRequest, error) {
	rows, err := db.pool.Query(ctx, `SELECT `+oauthRequestColumns+` FROM oauth_requests WHERE id = $1`, id)
	return oneOAuthRequest(rows, err)
}

// LockOAuthRequest returns an authorization request and locks it until
// the transaction ends, or returns ErrNotFound.
func (tx *Tx) LockOAuthRequest(ctx context.Context, id string) (OAuthRequest, error) {
	rows, err := tx.tx.Query(ctx, `SELECT `+oauthRequestColumns+` FROM oauth_requests WHERE id = $1 FOR UPDATE`, id)
	return oneOAuthRequest(rows, err)
}

func oneOAuthRequest(rows pgx.Rows, err error) (OAuthRequest, error) {
	if err != nil {
		return OAuthRequest{}, fmt.Errorf("store: read oauth request: %w", err)
	}
	q, err := pgx.CollectExactlyOneRow(rows, scanOAuthRequest)
	if errors.Is(err, pgx.ErrNoRows) {
		return OAuthRequest{}, ErrNotFound
	}
	if err != nil {
		return OAuthRequest{}, fmt.Errorf("store: read oauth request: %w", err)
	}
	return q, nil
}

// DenyOAuthRequest records that a person denied a request.
func (tx *Tx) DenyOAuthRequest(ctx context.Context, id, actorID string, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE oauth_requests SET decided_at = $3, decided_by_actor_id = $2 WHERE id = $1`, id, actorID, at); err != nil {
		return fmt.Errorf("store: deny oauth request: %w", err)
	}
	return nil
}

// OAuthGrant is a person's approval of a client.
type OAuthGrant struct {
	ID           string
	Client       string
	ActorID      string // the agent or app the client acts as
	OnBehalfOfID string // the person
	Scopes       []string
	Resource     string
	CreatedAt    time.Time
	LastUsedAt   *time.Time
	RevokedAt    *time.Time
}

// ApproveOAuthRequest creates the grant for an approved request and
// stores the hash of the code it issues.
func (tx *Tx) ApproveOAuthRequest(ctx context.Context, requestID string, g OAuthGrant, codeHash []byte, codeExpiresAt time.Time) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO oauth_grants (id, client, actor_id, on_behalf_of_actor_id, scopes, resource, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, g.ID, g.Client, g.ActorID, g.OnBehalfOfID, g.Scopes, g.Resource, g.CreatedAt)
	if err != nil {
		return fmt.Errorf("store: insert oauth grant: %w", err)
	}
	_, err = tx.tx.Exec(ctx, `UPDATE oauth_requests SET decided_at = $2, decided_by_actor_id = $3, grant_id = $4, code_hash = $5, code_expires_at = $6
		WHERE id = $1`, requestID, g.CreatedAt, g.OnBehalfOfID, g.ID, codeHash, codeExpiresAt)
	if err != nil {
		return fmt.Errorf("store: approve oauth request: %w", err)
	}
	return nil
}

// DeleteExpiredOAuthRequests deletes requests that expired before the
// given time and issued no code that is still needed.
func (db *DB) DeleteExpiredOAuthRequests(ctx context.Context, before time.Time) (int64, error) {
	tag, err := db.pool.Exec(ctx, `DELETE FROM oauth_requests WHERE expires_at < $1 AND (code_expires_at IS NULL OR code_expires_at < $1)`, before)
	if err != nil {
		return 0, fmt.Errorf("store: delete expired oauth requests: %w", err)
	}
	return tag.RowsAffected(), nil
}
