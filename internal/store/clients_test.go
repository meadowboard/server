package store

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
)

func TestAgentsAndOAuthClients(t *testing.T) {
	ctx := context.Background()
	db := migratedWorkspace(t)
	const clientID = "0193a5e0-0000-7000-8000-00000000c001"
	err := db.InTx(ctx, func(tx *Tx) error {
		if err := tx.InsertAgent(ctx, Agent{ActorID: agentID, OwnerActorID: humanID, AutonomyLevel: "propose", GrantedScopes: []string{"items:read"}}, testTime); err != nil {
			return err
		}
		return tx.InsertOAuthClient(ctx, OAuthClient{ID: clientID, ActorID: agentID, SecretHash: []byte{1, 2, 3}}, testTime)
	})
	if err != nil {
		t.Fatal(err)
	}

	a, err := db.GetAgent(ctx, agentID)
	if err != nil || a.OwnerActorID != humanID || a.AutonomyLevel != "propose" || !slices.Equal(a.GrantedScopes, []string{"items:read"}) {
		t.Fatalf("GetAgent = %+v, %v", a, err)
	}
	c, err := db.GetOAuthClient(ctx, clientID)
	if err != nil || c.ActorID != agentID || !bytes.Equal(c.SecretHash, []byte{1, 2, 3}) || c.Revoked {
		t.Fatalf("GetOAuthClient = %+v, %v", c, err)
	}

	if _, err := db.GetAgent(ctx, humanID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetAgent(human) error = %v, want ErrNotFound", err)
	}
	if _, err := db.GetOAuthClient(ctx, "0193a5e0-0000-7000-8000-00000000c002"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetOAuthClient(unknown) error = %v, want ErrNotFound", err)
	}
}
