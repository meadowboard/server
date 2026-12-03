package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// LockOAuthRequestByCode returns the request that issued a code and locks
// it until the transaction ends, or returns ErrNotFound.
func (tx *Tx) LockOAuthRequestByCode(ctx context.Context, codeHash []byte) (OAuthRequest, error) {
	rows, err := tx.tx.Query(ctx, `SELECT `+oauthRequestColumns+` FROM oauth_requests WHERE code_hash = $1 FOR UPDATE`, codeHash)
	return oneOAuthRequest(rows, err)
}

// MarkOAuthCodeUsed records that a request's code was exchanged.
func (tx *Tx) MarkOAuthCodeUsed(ctx context.Context, requestID string, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE oauth_requests SET code_used_at = $2 WHERE id = $1`, requestID, at); err != nil {
		return fmt.Errorf("store: use oauth code: %w", err)
	}
	return nil
}

// OAuthGrantState is a grant with its current refresh token.
type OAuthGrantState struct {
	OAuthGrant
	RefreshExpiresAt *time.Time
}

const oauthGrantColumns = `id::text, client, actor_id::text, on_behalf_of_actor_id::text, scopes, resource, created_at, last_used_at, revoked_at, refresh_expires_at`

func scanOAuthGrant(r pgx.CollectableRow) (OAuthGrantState, error) {
	var g OAuthGrantState
	return g, r.Scan(&g.ID, &g.Client, &g.ActorID, &g.OnBehalfOfID, &g.Scopes, &g.Resource, &g.CreatedAt, &g.LastUsedAt, &g.RevokedAt, &g.RefreshExpiresAt)
}

func oneOAuthGrant(rows pgx.Rows, err error) (OAuthGrantState, error) {
	if err != nil {
		return OAuthGrantState{}, fmt.Errorf("store: read oauth grant: %w", err)
	}
	g, err := pgx.CollectExactlyOneRow(rows, scanOAuthGrant)
	if errors.Is(err, pgx.ErrNoRows) {
		return OAuthGrantState{}, ErrNotFound
	}
	if err != nil {
		return OAuthGrantState{}, fmt.Errorf("store: read oauth grant: %w", err)
	}
	return g, nil
}

// LockOAuthGrant returns a grant and locks it until the transaction ends,
// or returns ErrNotFound.
func (tx *Tx) LockOAuthGrant(ctx context.Context, id string) (OAuthGrantState, error) {
	rows, err := tx.tx.Query(ctx, `SELECT `+oauthGrantColumns+` FROM oauth_grants WHERE id = $1 FOR UPDATE`, id)
	return oneOAuthGrant(rows, err)
}

// LockOAuthGrantByRefreshToken returns the grant whose current refresh
// token has the hash and locks it. A refresh token that was already
// replaced returns its grant with used set; an unknown one returns
// ErrNotFound.
func (tx *Tx) LockOAuthGrantByRefreshToken(ctx context.Context, hash []byte) (g OAuthGrantState, used bool, err error) {
	rows, err := tx.tx.Query(ctx, `SELECT `+oauthGrantColumns+` FROM oauth_grants WHERE refresh_token_hash = $1 FOR UPDATE`, hash)
	g, err = oneOAuthGrant(rows, err)
	if !errors.Is(err, ErrNotFound) {
		return g, false, err
	}
	rows, err = tx.tx.Query(ctx, `SELECT g.id::text, g.client, g.actor_id::text, g.on_behalf_of_actor_id::text, g.scopes, g.resource, g.created_at, g.last_used_at, g.revoked_at, g.refresh_expires_at
		FROM oauth_used_refresh_tokens u
		JOIN oauth_grants g ON g.id = u.grant_id WHERE u.token_hash = $1 FOR UPDATE OF g`, hash)
	g, err = oneOAuthGrant(rows, err)
	return g, err == nil, err
}

// SetRefreshToken gives a grant a new refresh token. The previous one, if
// any, is remembered as used, so presenting it again can be detected.
func (tx *Tx) SetRefreshToken(ctx context.Context, grantID string, previous, hash []byte, expiresAt, at time.Time) error {
	if previous != nil {
		if _, err := tx.tx.Exec(ctx, `INSERT INTO oauth_used_refresh_tokens (token_hash, grant_id, used_at) VALUES ($1, $2, $3)
			ON CONFLICT (token_hash) DO NOTHING`, previous, grantID, at); err != nil {
			return fmt.Errorf("store: remember refresh token: %w", err)
		}
	}
	_, err := tx.tx.Exec(ctx, `UPDATE oauth_grants SET refresh_token_hash = $2, refresh_expires_at = $3, last_used_at = $4 WHERE id = $1`,
		grantID, hash, expiresAt, at)
	if err != nil {
		return fmt.Errorf("store: set refresh token: %w", err)
	}
	return nil
}

// RevokedToken is an access token a revocation ended.
type RevokedToken struct {
	ID           string
	ActorID      string
	OnBehalfOfID string
}

// RevokeOAuthGrant revokes a grant, its refresh token and every access
// token issued from it, and returns those tokens. The caller appends a
// token.revoked event for each in the same transaction.
func (tx *Tx) RevokeOAuthGrant(ctx context.Context, grantID string, at time.Time) ([]RevokedToken, error) {
	if _, err := tx.tx.Exec(ctx, `UPDATE oauth_grants SET revoked_at = coalesce(revoked_at, $2), refresh_token_hash = NULL, refresh_expires_at = NULL
		WHERE id = $1`, grantID, at); err != nil {
		return nil, fmt.Errorf("store: revoke oauth grant: %w", err)
	}
	return tx.revokeTokens(ctx, `grant_id = $1`, grantID, at)
}

// RevokeToken revokes one unrevoked access token and returns it, or
// returns nothing when there is no such token.
func (tx *Tx) RevokeToken(ctx context.Context, tokenHash []byte, at time.Time) ([]RevokedToken, error) {
	return tx.revokeTokens(ctx, `token_hash = $1`, tokenHash, at)
}

func (tx *Tx) revokeTokens(ctx context.Context, where string, arg any, at time.Time) ([]RevokedToken, error) {
	rows, err := tx.tx.Query(ctx, `UPDATE tokens SET revoked_at = $2 WHERE `+where+` AND revoked_at IS NULL
		RETURNING id::text, actor_id::text, coalesce(on_behalf_of_actor_id::text, actor_id::text)`, arg, at)
	if err != nil {
		return nil, fmt.Errorf("store: revoke tokens: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (RevokedToken, error) {
		var t RevokedToken
		return t, r.Scan(&t.ID, &t.ActorID, &t.OnBehalfOfID)
	})
	if err != nil {
		return nil, fmt.Errorf("store: revoke tokens: %w", err)
	}
	return out, nil
}

// TouchOAuthClient records that a registered client was used.
func (tx *Tx) TouchOAuthClient(ctx context.Context, id string, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE oauth_clients SET last_used_at = $2 WHERE id::text = $1`, id, at); err != nil {
		return fmt.Errorf("store: touch oauth client: %w", err)
	}
	return nil
}

// TokenGrantID returns the grant and client an access token was issued
// from, for revocation; grantID is "" for tokens without a grant.
func (db *DB) TokenGrantID(ctx context.Context, tokenHash []byte) (grantID string, err error) {
	err = db.pool.QueryRow(ctx, `SELECT coalesce(grant_id::text, '') FROM tokens WHERE token_hash = $1`, tokenHash).Scan(&grantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("store: read token: %w", err)
	}
	return grantID, nil
}

// ListOAuthGrants returns a person's unrevoked grants, newest first.
func (db *DB) ListOAuthGrants(ctx context.Context, personID string) ([]OAuthGrantState, error) {
	rows, err := db.pool.Query(ctx, `SELECT `+oauthGrantColumns+` FROM oauth_grants
		WHERE on_behalf_of_actor_id = $1 AND revoked_at IS NULL ORDER BY created_at DESC, id DESC`, personID)
	if err != nil {
		return nil, fmt.Errorf("store: list oauth grants: %w", err)
	}
	grants, err := pgx.CollectRows(rows, scanOAuthGrant)
	if err != nil {
		return nil, fmt.Errorf("store: list oauth grants: %w", err)
	}
	return grants, nil
}

// DeleteUsedRefreshTokens forgets replaced refresh tokens used before the
// given time.
func (db *DB) DeleteUsedRefreshTokens(ctx context.Context, before time.Time) (int64, error) {
	tag, err := db.pool.Exec(ctx, `DELETE FROM oauth_used_refresh_tokens WHERE used_at < $1`, before)
	if err != nil {
		return 0, fmt.Errorf("store: delete used refresh tokens: %w", err)
	}
	return tag.RowsAffected(), nil
}
