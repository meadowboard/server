package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Agent holds the details of an actor of kind agent.
type Agent struct {
	ActorID       string
	OwnerActorID  string // the human responsible for the agent
	Description   string
	AutonomyLevel string // propose, auto_low_risk or auto
	GrantedScopes []string
	Builtin       *string    // the kind of built-in agent, such as setup_assistant; nil for others
	PausedAt      *time.Time // when a person paused it (pauseAgent); nil while it may work
}

// GetAgent returns the agent with the given actor id, or ErrNotFound.
func (db *DB) GetAgent(ctx context.Context, actorID string) (Agent, error) {
	var a Agent
	err := db.pool.QueryRow(ctx, `SELECT actor_id::text, owner_actor_id::text, description, autonomy_level, granted_scopes, builtin, paused_at
		FROM agents WHERE actor_id = $1`, actorID).
		Scan(&a.ActorID, &a.OwnerActorID, &a.Description, &a.AutonomyLevel, &a.GrantedScopes, &a.Builtin, &a.PausedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Agent{}, ErrNotFound
	}
	if err != nil {
		return Agent{}, fmt.Errorf("store: get agent: %w", err)
	}
	return a, nil
}

// InsertAgent adds the agent details for an existing agent actor.
func (tx *Tx) InsertAgent(ctx context.Context, a Agent, at time.Time) error {
	scopes := a.GrantedScopes
	if scopes == nil {
		scopes = []string{}
	}
	_, err := tx.tx.Exec(ctx, `INSERT INTO agents (actor_id, owner_actor_id, description, autonomy_level, granted_scopes, builtin, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`, a.ActorID, a.OwnerActorID, a.Description, a.AutonomyLevel, scopes, a.Builtin, at)
	if err != nil {
		return fmt.Errorf("store: insert agent: %w", err)
	}
	return nil
}

// OAuthClient is a credential an agent or app uses to get access tokens.
type OAuthClient struct {
	ID         string
	Kind       string // agent, app or registered
	ActorID    string // empty for registered clients
	SecretHash []byte // nil for registered clients
	Revoked    bool
	// Name and RedirectURIs are set for registered clients.
	Name         string
	RedirectURIs []string
}

// GetOAuthClient returns the OAuth client with the given id, or
// ErrNotFound. id must be a UUID.
func (db *DB) GetOAuthClient(ctx context.Context, id string) (OAuthClient, error) {
	var c OAuthClient
	err := db.pool.QueryRow(ctx, `SELECT id::text, kind, coalesce(actor_id::text, ''), secret_hash, revoked_at IS NOT NULL,
		coalesce(name, ''), redirect_uris
		FROM oauth_clients WHERE id = $1`, id).Scan(&c.ID, &c.Kind, &c.ActorID, &c.SecretHash, &c.Revoked, &c.Name, &c.RedirectURIs)
	if errors.Is(err, pgx.ErrNoRows) {
		return OAuthClient{}, ErrNotFound
	}
	if err != nil {
		return OAuthClient{}, fmt.Errorf("store: get oauth client: %w", err)
	}
	return c, nil
}

// InsertOAuthClient stores an OAuth client. Only the secret's hash is kept.
func (tx *Tx) InsertOAuthClient(ctx context.Context, c OAuthClient, at time.Time) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO oauth_clients (id, kind, actor_id, secret_hash, created_at) VALUES ($1, coalesce(nullif($2, ''), 'agent'), $3, $4, $5)`,
		c.ID, c.Kind, c.ActorID, c.SecretHash, at)
	if err != nil {
		return fmt.Errorf("store: insert oauth client: %w", err)
	}
	return nil
}

// SetAgentAutonomy sets an agent's autonomy level.
func (tx *Tx) SetAgentAutonomy(ctx context.Context, actorID, level string) error {
	tag, err := tx.tx.Exec(ctx, `UPDATE agents SET autonomy_level = $2, version = version + 1 WHERE actor_id = $1`, actorID, level)
	if err != nil {
		return fmt.Errorf("store: set agent autonomy: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
