package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Actor is anything that can act in a workspace: a human, an agent or an
// app.
type Actor struct {
	ID          string
	Kind        string // human, agent or app
	DisplayName string
	Status      string // active or disabled
	AccountID   string // empty unless Kind is human
	Erased      bool   // the person's data was erased (specs/erasure.md)
}

// GetActor returns an actor, or ErrNotFound.
func (db *DB) GetActor(ctx context.Context, id string) (Actor, error) {
	var a Actor
	err := db.pool.QueryRow(ctx, `SELECT id::text, kind, display_name, status, coalesce(account_id::text, ''), erased
		FROM actors WHERE id = $1`, id).Scan(&a.ID, &a.Kind, &a.DisplayName, &a.Status, &a.AccountID, &a.Erased)
	if errors.Is(err, pgx.ErrNoRows) {
		return Actor{}, ErrNotFound
	}
	if err != nil {
		return Actor{}, fmt.Errorf("store: get actor: %w", err)
	}
	return a, nil
}

// TokenGrant is what an access token allows.
type TokenGrant struct {
	TokenID      string
	Actor        Actor
	OnBehalfOfID string // empty when the token acts for its own actor
	Scopes       []string
	ExpiresAt    time.Time
	Revoked      bool
}

// GetTokenByHash returns the token with the given SHA-256 hash, or
// ErrNotFound. Callers check expiry, revocation and the actor's status.
func (db *DB) GetTokenByHash(ctx context.Context, hash []byte) (TokenGrant, error) {
	var g TokenGrant
	err := db.pool.QueryRow(ctx, `SELECT t.id::text, t.scopes, t.expires_at, t.revoked_at IS NOT NULL,
			coalesce(t.on_behalf_of_actor_id::text, ''),
			a.id::text, a.kind, a.display_name, a.status, coalesce(a.account_id::text, '')
		FROM tokens t JOIN actors a ON a.id = t.actor_id
		WHERE t.token_hash = $1`, hash).
		Scan(&g.TokenID, &g.Scopes, &g.ExpiresAt, &g.Revoked, &g.OnBehalfOfID,
			&g.Actor.ID, &g.Actor.Kind, &g.Actor.DisplayName, &g.Actor.Status, &g.Actor.AccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return TokenGrant{}, ErrNotFound
	}
	if err != nil {
		return TokenGrant{}, fmt.Errorf("store: get token: %w", err)
	}
	return g, nil
}

// InsertActor adds an actor. The caller appends the matching
// actor.created event in the same transaction.
func (tx *Tx) InsertActor(ctx context.Context, a Actor, at time.Time) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO actors (id, kind, account_id, display_name, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $6)`, a.ID, a.Kind, nullIfEmpty(a.AccountID), a.DisplayName, a.Status, at)
	if err != nil {
		return fmt.Errorf("store: insert actor: %w", err)
	}
	return nil
}

// NewToken is an access token to store. Only its hash is kept.
type NewToken struct {
	ID           string
	ActorID      string
	OnBehalfOfID string // empty when the token acts for its own actor
	ClientID     string // empty when not issued to an OAuth client
	GrantID      string // empty when not issued from a grant
	Resource     string // empty when not issued for a resource
	Hash         []byte
	Scopes       []string
	CreatedAt    time.Time
	ExpiresAt    time.Time
}

// InsertToken stores an access token. The caller appends the matching
// token.issued event in the same transaction.
func (tx *Tx) InsertToken(ctx context.Context, t NewToken) error {
	scopes := t.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	_, err := tx.tx.Exec(ctx, `INSERT INTO tokens (id, actor_id, on_behalf_of_actor_id, client_id, grant_id, resource, token_hash, scopes, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		t.ID, t.ActorID, nullIfEmpty(t.OnBehalfOfID), nullIfEmpty(t.ClientID), nullIfEmpty(t.GrantID), nullIfEmpty(t.Resource), t.Hash, scopes, t.CreatedAt, t.ExpiresAt)
	if err != nil {
		return fmt.Errorf("store: insert token: %w", err)
	}
	return nil
}

// SetActorStatus sets an actor's status to active or disabled. The caller
// appends the matching actor event in the same transaction.
func (tx *Tx) SetActorStatus(ctx context.Context, id, status string, at time.Time) error {
	tag, err := tx.tx.Exec(ctx, `UPDATE actors SET status = $2, updated_at = $3 WHERE id = $1`, id, status, at)
	if err != nil {
		return fmt.Errorf("store: set actor status: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
