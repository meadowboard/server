package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
)

// The authorization code flow's tokens (specs/auth.md, Tokens).
const (
	// RefreshTokenPrefix starts every refresh token.
	RefreshTokenPrefix = "mbr_"
	// RefreshTokenTTL is how long a refresh token stays valid without use.
	RefreshTokenTTL = 30 * 24 * time.Hour
)

// ErrInvalidGrant means the code or refresh token can't be used: it is
// wrong, expired, used or revoked, or doesn't match the client, redirect
// URI, verifier or resource, or the agent or person can no longer act.
var ErrInvalidGrant = errors.New("auth: invalid grant")

// GrantTokens are the tokens of a code exchange or refresh. RefreshToken
// is shown once and never stored.
type GrantTokens struct {
	IssuedToken
	RefreshToken string
}

// CodeExchange is a token request with grant_type=authorization_code.
type CodeExchange struct {
	Code         string
	ClientID     string
	RedirectURI  string
	CodeVerifier string
	Resource     string
}

// Grants issues tokens from authorization code grants.
type Grants struct {
	DB       *store.DB
	Clock    domain.Clock
	IDs      domain.IDGenerator
	IsMember IsMember
}

// ExchangeCode exchanges an authorization code for an access and a
// refresh token. Using a code a second time revokes everything issued
// from it.
func (g Grants) ExchangeCode(ctx context.Context, x CodeExchange) (GrantTokens, error) {
	now := g.Clock.Now()
	var out GrantTokens
	reused := false
	err := g.DB.InTx(ctx, func(tx *store.Tx) error {
		req, err := tx.LockOAuthRequestByCode(ctx, HashSecret(x.Code))
		if errors.Is(err, store.ErrNotFound) || (err == nil && req.GrantID == nil) {
			return ErrInvalidGrant
		}
		if err != nil {
			return err
		}
		if req.CodeUsedAt != nil {
			reused = true
			return g.revokeGrant(ctx, tx, *req.GrantID, "", now)
		}
		if req.CodeExpiresAt == nil || !now.Before(*req.CodeExpiresAt) || req.Client != x.ClientID || req.RedirectURI != x.RedirectURI ||
			req.Resource != x.Resource || !verifierMatches(x.CodeVerifier, req.CodeChallenge) {
			return ErrInvalidGrant
		}
		if err := tx.MarkOAuthCodeUsed(ctx, req.ID, now); err != nil {
			return err
		}
		grant, err := tx.LockOAuthGrant(ctx, *req.GrantID)
		if err != nil {
			return err
		}
		out, err = g.issue(ctx, tx, grant, nil, now)
		return err
	})
	if reused && err == nil {
		return GrantTokens{}, ErrInvalidGrant
	}
	return out, err
}

// Refresh exchanges a refresh token for new tokens. The refresh token is
// replaced; presenting a replaced one revokes the whole grant.
func (g Grants) Refresh(ctx context.Context, refreshToken, clientID, resource string) (GrantTokens, error) {
	now := g.Clock.Now()
	hash := HashSecret(refreshToken)
	var out GrantTokens
	reused := false
	err := g.DB.InTx(ctx, func(tx *store.Tx) error {
		grant, used, err := tx.LockOAuthGrantByRefreshToken(ctx, hash)
		if errors.Is(err, store.ErrNotFound) {
			return ErrInvalidGrant
		}
		if err != nil {
			return err
		}
		if grant.Client != clientID {
			return ErrInvalidGrant
		}
		if used {
			reused = true
			return g.revokeGrant(ctx, tx, grant.ID, "", now)
		}
		if grant.RevokedAt != nil || grant.RefreshExpiresAt == nil || !now.Before(*grant.RefreshExpiresAt) ||
			(resource != "" && resource != grant.Resource) {
			return ErrInvalidGrant
		}
		out, err = g.issue(ctx, tx, grant, hash, now)
		return err
	})
	if reused && err == nil {
		return GrantTokens{}, ErrInvalidGrant
	}
	return out, err
}

// issue checks that the grant's agent and person can still act, then
// issues an access token and a new refresh token.
func (g Grants) issue(ctx context.Context, tx *store.Tx, grant store.OAuthGrantState, previousRefresh []byte, now time.Time) (GrantTokens, error) {
	if grant.RevokedAt != nil {
		return GrantTokens{}, ErrInvalidGrant
	}
	scopes, err := g.effectiveScopes(ctx, grant.OAuthGrant)
	if err != nil {
		return GrantTokens{}, err
	}
	clientID := ""
	if _, err := uuid.Parse(grant.Client); err == nil {
		clientID = grant.Client
		if err := tx.TouchOAuthClient(ctx, clientID, now); err != nil {
			return GrantTokens{}, err
		}
	}
	tok, err := issueToken(ctx, tx, now, g.IDs, IssueTokenRequest{ActorID: grant.ActorID, OnBehalfOfID: grant.OnBehalfOfID, ClientID: clientID,
		GrantID: grant.ID, Resource: grant.Resource, Scopes: scopes, TTL: AccessTokenTTL})
	if err != nil {
		return GrantTokens{}, err
	}
	refresh, err := NewSecret(RefreshTokenPrefix)
	if err != nil {
		return GrantTokens{}, err
	}
	if err := tx.SetRefreshToken(ctx, grant.ID, previousRefresh, HashSecret(refresh), now.Add(RefreshTokenTTL), now); err != nil {
		return GrantTokens{}, err
	}
	return GrantTokens{IssuedToken: tok, RefreshToken: refresh}, nil
}

// effectiveScopes returns the scopes a token from the grant gets: the
// approved ones the agent or app is also granted. The agent or app and
// the person must be active, the person must be a member and still own
// the agent, and the app must be installed.
func (g Grants) effectiveScopes(ctx context.Context, grant store.OAuthGrant) ([]string, error) {
	actor, err := g.DB.GetActor(ctx, grant.ActorID)
	if err != nil {
		return nil, err
	}
	person, err := g.DB.GetActor(ctx, grant.OnBehalfOfID)
	if err != nil {
		return nil, err
	}
	if actor.Status != "active" || person.Status != "active" || person.Kind != "human" {
		return nil, ErrInvalidGrant
	}
	var granted []string
	switch actor.Kind {
	case "agent":
		agent, err := g.DB.GetAgent(ctx, actor.ID)
		if err != nil {
			return nil, err
		}
		if agent.OwnerActorID != person.ID || agent.Builtin != nil {
			return nil, ErrInvalidGrant
		}
		granted = agent.GrantedScopes
	case "app":
		granted, err = g.DB.GrantedScopes(ctx, actor.ID)
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrInvalidGrant // uninstalled
		}
		if err != nil {
			return nil, err
		}
	default:
		return nil, ErrInvalidGrant
	}
	if member, err := g.IsMember(ctx, person.AccountID); err != nil {
		return nil, err
	} else if !member {
		return nil, ErrInvalidGrant
	}
	var scopes []string
	for _, s := range grant.Scopes {
		if slices.Contains(granted, s) {
			scopes = append(scopes, s)
		}
	}
	if len(scopes) == 0 {
		return nil, ErrInvalidScope
	}
	return scopes, nil
}

// revokeGrant revokes a grant and its tokens, with a token.revoked event
// for each token. by is the person who revoked it, or "" when the server
// did because a code or refresh token was reused.
func (g Grants) revokeGrant(ctx context.Context, tx *store.Tx, grantID, by string, now time.Time) error {
	tokens, err := tx.RevokeOAuthGrant(ctx, grantID, now)
	if err != nil {
		return err
	}
	for _, t := range tokens {
		raw, err := json.Marshal(tokenRevokedPayload{TokenID: t.ID})
		if err != nil {
			return err
		}
		actor, onBehalfOf := t.ActorID, t.OnBehalfOfID
		if by != "" {
			actor, onBehalfOf = by, by
		}
		if _, err := tx.AppendEvent(ctx, store.NewEvent{ID: g.IDs.NewID().String(), Type: "token.revoked", SchemaVersion: 1,
			ActorID: actor, OnBehalfOfID: onBehalfOf, Subject: store.Subject{Kind: "actor", ID: t.ActorID},
			Payload: raw, Visibility: store.VisibilityAdmins, OccurredAt: now}); err != nil {
			return err
		}
	}
	return nil
}

// ErrGrantNotFound means the person has no such unrevoked grant.
var ErrGrantNotFound = errors.New("auth: grant not found")

// RevokeConnection revokes one of a person's grants with all its tokens.
func (g Grants) RevokeConnection(ctx context.Context, personID, grantID string) error {
	if _, err := uuid.Parse(grantID); err != nil {
		return ErrGrantNotFound
	}
	return g.DB.InTx(ctx, func(tx *store.Tx) error {
		grant, err := tx.LockOAuthGrant(ctx, grantID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && (grant.OnBehalfOfID != personID || grant.RevokedAt != nil)) {
			return ErrGrantNotFound
		}
		if err != nil {
			return err
		}
		return g.revokeGrant(ctx, tx, grantID, personID, g.Clock.Now())
	})
}

// RevokeAllConnections revokes every unrevoked grant the person approved,
// with all its tokens.
func (g Grants) RevokeAllConnections(ctx context.Context, personID string) error {
	grants, err := g.DB.ListOAuthGrants(ctx, personID)
	if err != nil {
		return err
	}
	for _, grant := range grants {
		if err := g.RevokeConnection(ctx, personID, grant.ID); err != nil && !errors.Is(err, ErrGrantNotFound) {
			return err
		}
	}
	return nil
}

// Revoke is RFC 7009 revocation by a public client: a refresh token
// revokes its grant, an access token from a grant revokes that token.
// Tokens of other clients, and unknown tokens, are left alone.
func (g Grants) Revoke(ctx context.Context, token, clientID string) error {
	hash := HashSecret(token)
	now := g.Clock.Now()
	return g.DB.InTx(ctx, func(tx *store.Tx) error {
		grant, _, err := tx.LockOAuthGrantByRefreshToken(ctx, hash)
		if err == nil {
			if grant.Client != clientID || grant.RevokedAt != nil {
				return nil
			}
			return g.revokeGrant(ctx, tx, grant.ID, "", now)
		}
		if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		grantID, err := g.DB.TokenGrantID(ctx, hash)
		if errors.Is(err, store.ErrNotFound) || (err == nil && grantID == "") {
			return nil
		}
		if err != nil {
			return err
		}
		if grant, err = tx.LockOAuthGrant(ctx, grantID); err != nil || grant.Client != clientID {
			return err
		}
		tokens, err := tx.RevokeToken(ctx, hash, now)
		if err != nil {
			return err
		}
		for _, t := range tokens {
			raw, err := json.Marshal(tokenRevokedPayload{TokenID: t.ID})
			if err != nil {
				return err
			}
			if _, err := tx.AppendEvent(ctx, store.NewEvent{ID: g.IDs.NewID().String(), Type: "token.revoked", SchemaVersion: 1,
				ActorID: t.ActorID, OnBehalfOfID: t.OnBehalfOfID, Subject: store.Subject{Kind: "actor", ID: t.ActorID},
				Payload: raw, Visibility: store.VisibilityAdmins, OccurredAt: now}); err != nil {
				return err
			}
		}
		return nil
	})
}

// verifierMatches checks a PKCE code verifier against an S256 challenge
// (RFC 7636): 43 to 128 unreserved characters.
func verifierMatches(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	for _, c := range verifier {
		if !unreserved(c) {
			return false
		}
	}
	sum := sha256.Sum256([]byte(verifier))
	return subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(challenge)) == 1
}

// unreserved reports whether c is an RFC 3986 unreserved character.
func unreserved(c rune) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune("-._~", c)
}
