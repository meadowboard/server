package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestOAuthRequestsAndRegisteredClients(t *testing.T) {
	ctx := context.Background()
	db := migratedWorkspace(t)
	const client, unused, req1, req2, grant = "0193a5e0-0000-7000-8000-00000000c001", "0193a5e0-0000-7000-8000-00000000c002",
		"0193a5e0-0000-7000-8000-00000000c101", "0193a5e0-0000-7000-8000-00000000c102", "0193a5e0-0000-7000-8000-00000000c201"
	for _, id := range []string{client, unused} {
		if err := db.RegisterOAuthClient(ctx, id, "Desk assistant", []string{"http://127.0.0.1/cb"}, testTime); err != nil {
			t.Fatal(err)
		}
	}
	c, err := db.GetOAuthClient(ctx, client)
	if err != nil || c.Kind != "registered" || c.ActorID != "" || c.SecretHash != nil || c.Name != "Desk assistant" || len(c.RedirectURIs) != 1 {
		t.Fatalf("client = %+v, %v", c, err)
	}
	// A registered client needs a redirect URI.
	if err := db.RegisterOAuthClient(ctx, "0193a5e0-0000-7000-8000-00000000c003", "x", []string{}, testTime); err == nil {
		t.Fatal("a client without redirect URIs was stored")
	}

	state := "xyz"
	for _, id := range []string{req1, req2} {
		err := db.InsertOAuthRequest(ctx, OAuthRequest{ID: id, Client: client, RedirectURI: "http://127.0.0.1/cb", CodeChallenge: "c", State: &state,
			Scopes: []string{"items:read"}, Resource: "https://acme.example.com/mcp", CreatedAt: testTime, ExpiresAt: testTime.Add(10 * time.Minute)})
		if err != nil {
			t.Fatal(err)
		}
	}
	err = db.InTx(ctx, func(tx *Tx) error {
		q, err := tx.LockOAuthRequest(ctx, req1)
		if err != nil || q.DecidedAt != nil || *q.State != "xyz" {
			t.Errorf("locked = %+v, %v", q, err)
		}
		if err := tx.ApproveOAuthRequest(ctx, req1, OAuthGrant{ID: grant, Client: client, ActorID: agentID, OnBehalfOfID: humanID,
			Scopes: []string{"items:read"}, Resource: q.Resource, CreatedAt: testTime}, []byte("code-hash"), testTime.Add(time.Minute)); err != nil {
			return err
		}
		return tx.DenyOAuthRequest(ctx, req2, humanID, testTime)
	})
	if err != nil {
		t.Fatal(err)
	}
	if q, err := db.GetOAuthRequest(ctx, req1); err != nil || q.GrantID == nil || *q.GrantID != grant || q.DecidedAt == nil || q.CodeExpiresAt == nil {
		t.Fatalf("approved = %+v, %v", q, err)
	}
	if q, err := db.GetOAuthRequest(ctx, req2); err != nil || q.GrantID != nil || q.DecidedAt == nil {
		t.Fatalf("denied = %+v, %v", q, err)
	}

	// Expired requests go, unless their code is still valid.
	if n, err := db.DeleteExpiredOAuthRequests(ctx, testTime.Add(30*time.Second)); err != nil || n != 0 {
		t.Fatalf("deleted %d, %v", n, err)
	}
	if n, err := db.DeleteExpiredOAuthRequests(ctx, testTime.Add(11*time.Minute)); err != nil || n != 2 {
		t.Fatalf("deleted %d, %v", n, err)
	}
	if _, err := db.GetOAuthRequest(ctx, req1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("request still there: %v", err)
	}
	// Unused clients go; a client with a grant stays.
	if n, err := db.DeleteUnusedRegisteredClients(ctx, testTime.Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("deleted %d clients, %v", n, err)
	}
	if _, err := db.GetOAuthClient(ctx, client); err != nil {
		t.Fatalf("the client with a grant: %v", err)
	}
	if _, err := db.GetOAuthClient(ctx, unused); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the unused client: %v", err)
	}
}
