package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
)

// ClientSecretPrefix starts every OAuth client secret.
const ClientSecretPrefix = "mbcs_"

// AccessTokenTTL is how long a token from the client credentials grant
// lives. Agents request a new one when it expires.
const AccessTokenTTL = time.Hour

var (
	// ErrInvalidClient means the client is unknown, revoked, has the wrong
	// secret, or its actor (or the agent's owner) is not active.
	ErrInvalidClient = errors.New("auth: invalid client")
	// ErrUnauthorizedClient means the client may not use this grant.
	ErrUnauthorizedClient = errors.New("auth: client may not use this grant")
	// ErrInvalidScope means a requested scope was not granted to the client.
	ErrInvalidScope = errors.New("auth: scope not granted")
)

// ClientCredentials runs the OAuth 2.1 client credentials grant for an
// agent. The token acts on behalf of the agent's owner and carries the
// requested scopes, or all granted scopes when none are requested.
func ClientCredentials(ctx context.Context, db *store.DB, clock domain.Clock, ids domain.IDGenerator, clientID, secret string, scopes []string) (IssuedToken, error) {
	if _, err := uuid.Parse(clientID); err != nil {
		return IssuedToken{}, ErrInvalidClient
	}
	client, err := db.GetOAuthClient(ctx, clientID)
	if errors.Is(err, store.ErrNotFound) {
		return IssuedToken{}, ErrInvalidClient
	}
	if err != nil {
		return IssuedToken{}, err
	}
	if client.Revoked || subtle.ConstantTimeCompare(client.SecretHash, HashSecret(secret)) != 1 {
		return IssuedToken{}, ErrInvalidClient
	}
	actor, err := db.GetActor(ctx, client.ActorID)
	if err != nil {
		return IssuedToken{}, err
	}
	if actor.Status != "active" {
		return IssuedToken{}, ErrInvalidClient
	}
	if actor.Kind != "agent" {
		return IssuedToken{}, ErrUnauthorizedClient
	}
	agent, err := db.GetAgent(ctx, actor.ID)
	if err != nil {
		return IssuedToken{}, err
	}
	owner, err := db.GetActor(ctx, agent.OwnerActorID)
	if err != nil {
		return IssuedToken{}, err
	}
	if owner.Status != "active" {
		return IssuedToken{}, ErrInvalidClient
	}
	if len(scopes) == 0 {
		scopes = agent.GrantedScopes
	}
	for _, s := range scopes {
		if !slices.Contains(agent.GrantedScopes, s) {
			return IssuedToken{}, ErrInvalidScope
		}
	}
	return IssueToken(ctx, db, clock, ids, IssueTokenRequest{
		ActorID:      actor.ID,
		OnBehalfOfID: owner.ID,
		ClientID:     client.ID,
		Scopes:       slices.Compact(slices.Sorted(slices.Values(scopes))),
		TTL:          AccessTokenTTL,
	})
}
