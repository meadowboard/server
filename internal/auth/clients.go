package auth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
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
	// secret, or its actor (or the agent's owner) is not active, or the
	// owner is no longer a member of the workspace.
	ErrInvalidClient = errors.New("auth: invalid client")
	// ErrUnauthorizedClient means the client may not use this grant.
	ErrUnauthorizedClient = errors.New("auth: client may not use this grant")
	// ErrInvalidScope means a requested scope was not granted to the client.
	ErrInvalidScope = errors.New("auth: scope not granted")
)

// IsMember reports whether an account is a member of the workspace.
type IsMember func(ctx context.Context, accountID string) (bool, error)

// ClientCredentials runs the OAuth 2.1 client credentials grant for an
// agent or an installed app. An agent's token acts on behalf of the
// agent's owner, who must be active and still a member of the workspace;
// an app's token acts for the app itself. The token carries the requested
// scopes, or all granted scopes when none are requested.
func ClientCredentials(ctx context.Context, db *store.DB, clock domain.Clock, ids domain.IDGenerator, isMember IsMember, clientID, secret string, scopes []string) (IssuedToken, error) {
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
	if actor.Kind == "app" {
		return appClientCredentials(ctx, db, clock, ids, actor.ID, client.ID, scopes)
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
	if member, err := isMember(ctx, owner.AccountID); err != nil {
		return IssuedToken{}, err
	} else if !member {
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

// appClientCredentials issues an installed app a token that acts for the
// app itself, with at most its granted scopes (specs/auth.md).
func appClientCredentials(ctx context.Context, db *store.DB, clock domain.Clock, ids domain.IDGenerator, appID, clientID string, scopes []string) (IssuedToken, error) {
	granted, err := db.GrantedScopes(ctx, appID)
	if errors.Is(err, store.ErrNotFound) {
		return IssuedToken{}, ErrInvalidClient // uninstalled
	}
	if err != nil {
		return IssuedToken{}, err
	}
	if len(scopes) == 0 {
		scopes = granted
	}
	for _, s := range scopes {
		if !slices.Contains(granted, s) {
			return IssuedToken{}, ErrInvalidScope
		}
	}
	return IssueToken(ctx, db, clock, ids, IssueTokenRequest{
		ActorID:  appID,
		ClientID: clientID,
		Scopes:   slices.Compact(slices.Sorted(slices.Values(scopes))),
		TTL:      AccessTokenTTL,
	})
}

// ErrAgentNotFound means the agent does not exist.
var ErrAgentNotFound = errors.New("auth: agent not found")

// ErrNotAllowed means the caller may not manage the agent's credentials.
var ErrNotAllowed = errors.New("auth: not allowed")

// ErrBuiltinAgent means the agent is built in and never gets credentials.
var ErrBuiltinAgent = errors.New("auth: built-in agent")

// Manager is a human signed in with a session who manages an agent.
type Manager struct {
	ActorID string
	Role    string // the workspace role
}

// AgentCredentials are an agent's new OAuth client. Secret is shown once
// and never stored.
type AgentCredentials struct {
	ClientID string
	Secret   string
}

type clientSecretCreatedPayload struct {
	ClientID        string  `json:"client_id"`
	RevokedClientID *string `json:"revoked_client_id"`
}

type tokenRevokedPayload struct {
	TokenID string `json:"token_id"`
}

// RotateAgentClient creates a new OAuth client for an agent and revokes
// its previous one, recording agent.client_secret_created (visible to the
// agent's owner and admins). With revokeTokens it also revokes every token
// of the agent, each with token.revoked. Only the agent's owner and
// workspace owners and admins may do it.
func RotateAgentClient(ctx context.Context, db *store.DB, clock domain.Clock, ids domain.IDGenerator, by Manager, agentID string, revokeTokens bool) (AgentCredentials, error) {
	secret, err := NewSecret(ClientSecretPrefix)
	if err != nil {
		return AgentCredentials{}, err
	}
	creds := AgentCredentials{ClientID: ids.NewID().String(), Secret: secret}
	now := clock.Now()
	err = db.InTx(ctx, func(tx *store.Tx) error {
		agent, err := tx.LockAgent(ctx, agentID)
		if errors.Is(err, store.ErrNotFound) {
			return ErrAgentNotFound
		}
		if err != nil {
			return err
		}
		if agent.OwnerActorID != by.ActorID && by.Role != "owner" && by.Role != "admin" {
			return ErrNotAllowed
		}
		if agent.Builtin != nil {
			return ErrBuiltinAgent
		}
		revoked, err := tx.ReplaceOAuthClient(ctx, store.OAuthClient{ID: creds.ClientID, ActorID: agentID, SecretHash: HashSecret(secret)}, now)
		if err != nil {
			return err
		}
		emit := func(eventType, visibility string, payload any) error {
			raw, err := json.Marshal(payload)
			if err != nil {
				return err
			}
			_, err = tx.AppendEvent(ctx, store.NewEvent{ID: ids.NewID().String(), Type: eventType, SchemaVersion: 1,
				ActorID: by.ActorID, OnBehalfOfID: by.ActorID, Subject: store.Subject{Kind: "actor", ID: agentID},
				Payload: raw, Visibility: visibility, OccurredAt: now})
			return err
		}
		p := clientSecretCreatedPayload{ClientID: creds.ClientID}
		if revoked != "" {
			p.RevokedClientID = &revoked
		}
		if err := emit("agent.client_secret_created", store.VisibilityAgentOwner, p); err != nil {
			return err
		}
		if !revokeTokens {
			return nil
		}
		tokens, err := tx.RevokeTokens(ctx, agentID, nil, now)
		if err != nil {
			return err
		}
		for _, id := range tokens {
			if err := emit("token.revoked", store.VisibilityAdmins, tokenRevokedPayload{TokenID: id}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return AgentCredentials{}, err
	}
	return creds, nil
}
