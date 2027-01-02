package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
)

// TokenPrefix starts every access token, so leaked tokens are easy to
// recognise and scan for.
const TokenPrefix = "mbt_"

// NewSecret returns a new random secret with the given prefix: 32 random
// bytes, base64url-encoded.
func NewSecret(prefix string) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("auth: random secret: %w", err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// HashSecret returns the SHA-256 hash stored for a secret. Secrets are 256
// random bits, so a fast hash is enough.
func HashSecret(secret string) []byte {
	h := sha256.Sum256([]byte(secret))
	return h[:]
}

// IssueTokenRequest describes the token to issue.
type IssueTokenRequest struct {
	ActorID      string
	OnBehalfOfID string // the actor the token acts for; ActorID when acting for itself
	ClientID     string // optional OAuth client
	GrantID      string // the grant of the authorization code flow, if any
	Resource     string // the resource the token was requested for, if any
	Scopes       []string
	TTL          time.Duration
}

// IssuedToken is a new access token. Token is shown to the caller once
// and never stored.
type IssuedToken struct {
	ID        string
	Token     string
	Scopes    []string
	ExpiresAt time.Time
}

// IssueToken creates an access token and records a token.issued event in
// the same transaction. The event never contains the token.
func IssueToken(ctx context.Context, db *store.DB, clock domain.Clock, ids domain.IDGenerator, req IssueTokenRequest) (IssuedToken, error) {
	var tok IssuedToken
	err := db.InTx(ctx, func(tx *store.Tx) error {
		var err error
		tok, err = issueToken(ctx, tx, clock.Now(), ids, req)
		return err
	})
	return tok, err
}

// issueToken is IssueToken inside a transaction.
func issueToken(ctx context.Context, tx *store.Tx, now time.Time, ids domain.IDGenerator, req IssueTokenRequest) (IssuedToken, error) {
	if req.ActorID == "" || req.TTL <= 0 {
		return IssuedToken{}, errors.New("auth: a token needs an actor and a positive TTL")
	}
	onBehalfOf := req.OnBehalfOfID
	if onBehalfOf == "" {
		onBehalfOf = req.ActorID
	}
	secret, err := NewSecret(TokenPrefix)
	if err != nil {
		return IssuedToken{}, err
	}
	tok := store.NewToken{
		ID:        ids.NewID().String(),
		ActorID:   req.ActorID,
		ClientID:  req.ClientID,
		GrantID:   req.GrantID,
		Resource:  req.Resource,
		Hash:      HashSecret(secret),
		Scopes:    req.Scopes,
		CreatedAt: now,
		ExpiresAt: now.Add(req.TTL),
	}
	if onBehalfOf != req.ActorID {
		tok.OnBehalfOfID = onBehalfOf
	}
	payload, err := json.Marshal(map[string]any{"token_id": tok.ID, "scopes": req.Scopes, "expires_at": tok.ExpiresAt})
	if err != nil {
		return IssuedToken{}, err
	}
	if err := tx.InsertToken(ctx, tok); err != nil {
		return IssuedToken{}, err
	}
	_, err = tx.AppendEvent(ctx, store.NewEvent{
		ID:            ids.NewID().String(),
		Type:          "token.issued",
		SchemaVersion: 1,
		ActorID:       req.ActorID,
		OnBehalfOfID:  onBehalfOf,
		Subject:       store.Subject{Kind: "actor", ID: req.ActorID},
		Payload:       payload,
		Visibility:    store.VisibilityAdmins,
		OccurredAt:    now,
	})
	if err != nil {
		return IssuedToken{}, err
	}
	return IssuedToken{ID: tok.ID, Token: secret, Scopes: req.Scopes, ExpiresAt: tok.ExpiresAt}, nil
}

// Scopes lists every OAuth scope (OAuthScope in specs/openapi/v1.yaml).
// Sessions have all of them.
var Scopes = []string{
	"attachments:write", "comments:read", "comments:write", "confidential:read", "config:propose", "items:propose",
	"items:read", "items:write", "members:read", "projects:read", "projects:write", "requests:read", "requests:reply", "requests:submit", "requests:write",
}

// RevokeAccessToken revokes an access token the server issued for itself,
// such as a setup assistant's, and records token.revoked in the same
// transaction. Revoking a revoked or unknown token does nothing.
func RevokeAccessToken(ctx context.Context, db *store.DB, clock domain.Clock, ids domain.IDGenerator, token string) error {
	now := clock.Now()
	return db.InTx(ctx, func(tx *store.Tx) error {
		tokens, err := tx.RevokeToken(ctx, HashSecret(token), now)
		if err != nil {
			return err
		}
		for _, t := range tokens {
			raw, err := json.Marshal(tokenRevokedPayload{TokenID: t.ID})
			if err != nil {
				return err
			}
			if _, err := tx.AppendEvent(ctx, store.NewEvent{ID: ids.NewID().String(), Type: "token.revoked", SchemaVersion: 1,
				ActorID: t.ActorID, OnBehalfOfID: t.OnBehalfOfID, Subject: store.Subject{Kind: "actor", ID: t.ActorID},
				Payload: raw, Visibility: store.VisibilityAdmins, OccurredAt: now}); err != nil {
				return err
			}
		}
		return nil
	})
}
