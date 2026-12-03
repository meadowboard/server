package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestGetActor(t *testing.T) {
	ctx := context.Background()
	db := migratedWorkspace(t)

	got, err := db.GetActor(ctx, agentID)
	if err != nil {
		t.Fatalf("GetActor: %v", err)
	}
	if want := (Actor{ID: agentID, Kind: "agent", DisplayName: "agent", Status: "active"}); got != want {
		t.Fatalf("actor = %+v, want %+v", got, want)
	}
	if _, err := db.GetActor(ctx, "0193a5e0-0000-7000-8000-00000000ffff"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown actor: err = %v, want ErrNotFound", err)
	}
}

func TestGetTokenByHash(t *testing.T) {
	ctx := context.Background()
	db := migratedWorkspace(t)
	hash := sha256.Sum256([]byte("mbt_secret"))
	expires := testTime.Add(time.Hour)
	if _, err := db.pool.Exec(ctx, `INSERT INTO tokens (id, actor_id, on_behalf_of_actor_id, token_hash, scopes, created_at, expires_at)
		VALUES ('0193a5e0-0000-7000-8000-0000000a0001', $1, $2, $3, '{items:read,items:propose}', $4, $5)`,
		agentID, humanID, hash[:], testTime, expires); err != nil {
		t.Fatalf("insert token: %v", err)
	}

	g, err := db.GetTokenByHash(ctx, hash[:])
	if err != nil {
		t.Fatalf("GetTokenByHash: %v", err)
	}
	if g.Actor.ID != agentID || g.OnBehalfOfID != humanID || !slices.Equal(g.Scopes, []string{"items:read", "items:propose"}) ||
		!g.ExpiresAt.Equal(expires) || g.Revoked {
		t.Fatalf("grant = %+v", g)
	}

	other := sha256.Sum256([]byte("mbt_other"))
	if _, err := db.GetTokenByHash(ctx, other[:]); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown token: err = %v, want ErrNotFound", err)
	}
}
