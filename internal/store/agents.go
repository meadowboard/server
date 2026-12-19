package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// AgentRecord is an agent actor with its details, as agent management
// mutations read it.
type AgentRecord struct {
	Agent
	DisplayName string
	Status      string // active or disabled
	ModelHint   *string
}

// LockAgent locks an agent for update and returns it, or ErrNotFound when
// the actor doesn't exist or isn't an agent.
func (tx *Tx) LockAgent(ctx context.Context, actorID string) (AgentRecord, error) {
	var a AgentRecord
	err := tx.tx.QueryRow(ctx, `SELECT g.actor_id::text, g.owner_actor_id::text, g.description, g.autonomy_level, g.granted_scopes,
			g.builtin, g.model_hint, a.display_name, a.status, g.paused_at
		FROM agents g JOIN actors a ON a.id = g.actor_id
		WHERE g.actor_id = $1 FOR UPDATE OF g, a`, actorID).
		Scan(&a.ActorID, &a.OwnerActorID, &a.Description, &a.AutonomyLevel, &a.GrantedScopes, &a.Builtin, &a.ModelHint, &a.DisplayName, &a.Status, &a.PausedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AgentRecord{}, ErrNotFound
	}
	if err != nil {
		return AgentRecord{}, fmt.Errorf("store: lock agent: %w", err)
	}
	return a, nil
}

// InsertAgentRecord adds an agent actor with its details. The caller
// appends the matching actor.created event in the same transaction.
func (tx *Tx) InsertAgentRecord(ctx context.Context, a AgentRecord, at time.Time) error {
	if err := tx.InsertActor(ctx, Actor{ID: a.ActorID, Kind: "agent", DisplayName: a.DisplayName, Status: "active"}, at); err != nil {
		return err
	}
	if err := tx.InsertAgent(ctx, a.Agent, at); err != nil {
		return err
	}
	if a.ModelHint != nil {
		if _, err := tx.tx.Exec(ctx, `UPDATE agents SET model_hint = $2 WHERE actor_id = $1`, a.ActorID, *a.ModelHint); err != nil {
			return fmt.Errorf("store: set agent model hint: %w", err)
		}
	}
	return nil
}

// UpdateAgentRecord writes an agent's name and details. The caller appends
// the matching agent.updated event in the same transaction.
func (tx *Tx) UpdateAgentRecord(ctx context.Context, a AgentRecord, at time.Time) error {
	scopes := a.GrantedScopes
	if scopes == nil {
		scopes = []string{}
	}
	if _, err := tx.tx.Exec(ctx, `UPDATE actors SET display_name = $2, updated_at = $3 WHERE id = $1`, a.ActorID, a.DisplayName, at); err != nil {
		return fmt.Errorf("store: update agent actor: %w", err)
	}
	_, err := tx.tx.Exec(ctx, `UPDATE agents SET owner_actor_id = $2, description = $3, autonomy_level = $4, granted_scopes = $5,
			model_hint = $6, updated_at = $7, version = version + 1
		WHERE actor_id = $1`, a.ActorID, a.OwnerActorID, a.Description, a.AutonomyLevel, scopes, a.ModelHint, at)
	if err != nil {
		return fmt.Errorf("store: update agent: %w", err)
	}
	return nil
}

// RevokeTokens revokes an actor's live tokens and returns their ids. With
// keepScopes set, only tokens carrying a scope outside it are revoked;
// with nil, every token is. The caller appends a token.revoked event for
// each id in the same transaction.
func (tx *Tx) RevokeTokens(ctx context.Context, actorID string, keepScopes []string, at time.Time) ([]string, error) {
	query := `UPDATE tokens SET revoked_at = $2
		WHERE actor_id = $1 AND revoked_at IS NULL AND expires_at > $2`
	args := []any{actorID, at}
	if keepScopes != nil {
		query += ` AND NOT (scopes <@ $3)`
		args = append(args, keepScopes)
	}
	rows, err := tx.tx.Query(ctx, query+` RETURNING id::text`, args...)
	if err != nil {
		return nil, fmt.Errorf("store: revoke tokens: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: revoke tokens: %w", err)
	}
	return ids, nil
}

// RevokeOAuthClients revokes every OAuth client of an actor.
func (tx *Tx) RevokeOAuthClients(ctx context.Context, actorID string, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE oauth_clients SET revoked_at = $2 WHERE actor_id = $1 AND revoked_at IS NULL`, actorID, at); err != nil {
		return fmt.Errorf("store: revoke oauth clients: %w", err)
	}
	return nil
}

// SupersedeOpenProposals marks every open proposal of a proposer as
// superseded and returns their subjects. The caller appends a
// proposal.superseded event for each in the same transaction.
func (tx *Tx) SupersedeOpenProposals(ctx context.Context, proposerID string, at time.Time) ([]Subject, error) {
	rows, err := tx.tx.Query(ctx, `UPDATE proposals SET status = 'superseded', updated_at = $2, version = version + 1
		WHERE proposer_actor_id = $1 AND status = 'open'
		RETURNING id::text, project_id::text`, proposerID, at)
	if err != nil {
		return nil, fmt.Errorf("store: supersede proposals: %w", err)
	}
	subjects, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Subject, error) {
		s := Subject{Kind: "proposal"}
		return s, r.Scan(&s.ID, &s.ProjectID)
	})
	if err != nil {
		return nil, fmt.Errorf("store: supersede proposals: %w", err)
	}
	return subjects, nil
}

const agentRecordColumns = `g.actor_id::text, g.owner_actor_id::text, g.description, g.autonomy_level, g.granted_scopes,
	g.builtin, g.model_hint, a.display_name, a.status, g.created_at, g.paused_at,
	(SELECT c.id::text FROM oauth_clients c WHERE c.actor_id = g.actor_id AND c.revoked_at IS NULL ORDER BY c.created_at DESC LIMIT 1)`

// AgentListing is an agent as the agents endpoints return it.
type AgentListing struct {
	AgentRecord
	CreatedAt time.Time
	ClientID  *string // the current OAuth client, if credentials exist
}

func scanAgentListing(r pgx.Row) (AgentListing, error) {
	var a AgentListing
	err := r.Scan(&a.ActorID, &a.OwnerActorID, &a.Description, &a.AutonomyLevel, &a.GrantedScopes,
		&a.Builtin, &a.ModelHint, &a.DisplayName, &a.Status, &a.CreatedAt, &a.PausedAt, &a.ClientID)
	return a, err
}

// GetAgentListing returns one agent, or ErrNotFound.
func (db *DB) GetAgentListing(ctx context.Context, actorID string) (AgentListing, error) {
	a, err := scanAgentListing(db.pool.QueryRow(ctx, `SELECT `+agentRecordColumns+`
		FROM agents g JOIN actors a ON a.id = g.actor_id WHERE g.actor_id = $1`, actorID))
	if errors.Is(err, pgx.ErrNoRows) {
		return AgentListing{}, ErrNotFound
	}
	if err != nil {
		return AgentListing{}, fmt.Errorf("store: get agent: %w", err)
	}
	return a, nil
}

// AgentCursor is the position after which ListAgents continues.
type AgentCursor struct {
	CreatedAt time.Time
	ID        string
}

// ListAgents returns up to limit agents in creation order, optionally only
// those with the given status.
func (db *DB) ListAgents(ctx context.Context, status string, after *AgentCursor, limit int) ([]AgentListing, error) {
	where, args := "true", []any{}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if status != "" {
		where += " AND a.status = " + arg(status)
	}
	if after != nil {
		where += " AND (g.created_at, g.actor_id) > (" + arg(after.CreatedAt) + ", " + arg(after.ID) + "::uuid)"
	}
	rows, err := db.pool.Query(ctx, `SELECT `+agentRecordColumns+` FROM agents g JOIN actors a ON a.id = g.actor_id
		WHERE `+where+` ORDER BY g.created_at, g.actor_id LIMIT `+arg(limit), args...)
	if err != nil {
		return nil, fmt.Errorf("store: list agents: %w", err)
	}
	agents, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (AgentListing, error) { return scanAgentListing(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list agents: %w", err)
	}
	return agents, nil
}

// ReplaceOAuthClient revokes an actor's current OAuth clients and stores a
// new one. It returns the id of the client it revoked, or "" when there
// was none.
func (tx *Tx) ReplaceOAuthClient(ctx context.Context, c OAuthClient, at time.Time) (string, error) {
	var revoked *string
	err := tx.tx.QueryRow(ctx, `WITH r AS (
			UPDATE oauth_clients SET revoked_at = $2 WHERE actor_id = $1 AND revoked_at IS NULL RETURNING id, created_at
		) SELECT (SELECT id::text FROM r ORDER BY created_at DESC LIMIT 1)`, c.ActorID, at).Scan(&revoked)
	if err != nil {
		return "", fmt.Errorf("store: revoke oauth clients: %w", err)
	}
	if err := tx.InsertOAuthClient(ctx, c, at); err != nil {
		return "", err
	}
	if revoked == nil {
		return "", nil
	}
	return *revoked, nil
}

// BuiltinAgentTaken reports whether a person already has a built-in agent
// of a kind.
func (tx *Tx) BuiltinAgentTaken(ctx context.Context, ownerID, kind string) (bool, error) {
	var taken bool
	if err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM agents WHERE owner_actor_id = $1 AND builtin = $2)`, ownerID, kind).Scan(&taken); err != nil {
		return false, fmt.Errorf("store: builtin agent taken: %w", err)
	}
	return taken, nil
}

// BuiltinAgent returns a person's built-in agent of a kind, or
// ErrNotFound.
func (db *DB) BuiltinAgent(ctx context.Context, ownerID, kind string) (AgentListing, error) {
	a, err := scanAgentListing(db.pool.QueryRow(ctx, `SELECT `+agentRecordColumns+`
		FROM agents g JOIN actors a ON a.id = g.actor_id WHERE g.owner_actor_id = $1 AND g.builtin = $2`, ownerID, kind))
	if errors.Is(err, pgx.ErrNoRows) {
		return AgentListing{}, ErrNotFound
	}
	if err != nil {
		return AgentListing{}, fmt.Errorf("store: builtin agent: %w", err)
	}
	return a, nil
}

// LockBuiltinAgent locks the person's actor row, so that two
// transactions can't both create their built-in agent of a kind, and
// returns that agent's actor id, or ErrNotFound when they have none.
func (tx *Tx) LockBuiltinAgent(ctx context.Context, ownerID, kind string) (string, error) {
	if _, err := tx.tx.Exec(ctx, `SELECT 1 FROM actors WHERE id = $1 FOR UPDATE`, ownerID); err != nil {
		return "", fmt.Errorf("store: lock builtin agent: %w", err)
	}
	var id string
	err := tx.tx.QueryRow(ctx, `SELECT actor_id::text FROM agents WHERE owner_actor_id = $1 AND builtin = $2`, ownerID, kind).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("store: lock builtin agent: %w", err)
	}
	return id, nil
}

// SetAgentPause records that an agent is paused since at, or, with nil,
// that it may work again.
func (tx *Tx) SetAgentPause(ctx context.Context, actorID string, at *time.Time) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE agents SET paused_at = $2 WHERE actor_id = $1`, actorID, at); err != nil {
		return fmt.Errorf("store: set agent pause: %w", err)
	}
	return nil
}
