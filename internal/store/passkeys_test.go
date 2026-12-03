package store

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
)

func TestPasskeysAndChallenges(t *testing.T) {
	ctx := context.Background()
	db := migratedControlPlane(t)
	const ws, ada, grace = "0193a5e0-0000-7000-8000-0000000c0001", "0193a5e0-0000-7000-8000-0000000c0101", "0193a5e0-0000-7000-8000-0000000c0102"
	insertWorkspace(t, db, ws, "acme", "active")
	insertAccount(t, db, ada, "ada@example.com")
	insertAccount(t, db, grace, "grace@example.com")

	if acc, err := db.GetAccount(ctx, ada); err != nil || acc.Email != "ada@example.com" {
		t.Fatalf("GetAccount = %+v, %v", acc, err)
	}
	if _, err := db.GetAccount(ctx, "0193a5e0-0000-7000-8000-0000000c0199"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetAccount of an unknown id = %v", err)
	}

	// The user handle is set once.
	h, err := db.WebAuthnUserHandle(ctx, ada, []byte("handle-1"))
	if err != nil || string(h) != "handle-1" {
		t.Fatalf("WebAuthnUserHandle = %q, %v", h, err)
	}
	if h, err = db.WebAuthnUserHandle(ctx, ada, []byte("handle-2")); err != nil || string(h) != "handle-1" {
		t.Fatalf("second WebAuthnUserHandle = %q, %v", h, err)
	}
	if acc, err := db.GetAccountByWebAuthnHandle(ctx, []byte("handle-1")); err != nil || acc.ID != ada {
		t.Fatalf("GetAccountByWebAuthnHandle = %+v, %v", acc, err)
	}
	if _, err := db.GetAccountByWebAuthnHandle(ctx, []byte("other")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown handle = %v", err)
	}

	// Passkeys are added, listed, used and removed, each change audited.
	pk := Passkey{ID: "0193a5e0-0000-7000-8000-0000000d0001", AccountID: ada, Name: "Laptop", CredentialID: []byte("cred-1"),
		PublicKey: []byte("key"), SignCount: 3, Record: []byte(`{}`), CreatedAt: testTime}
	const session = "0193a5e0-0000-7000-8000-0000000f0001"
	if err := db.AddPasskey(ctx, pk, ws, session, "0193a5e0-0000-7000-8000-0000000a0001"); err != nil {
		t.Fatal(err)
	}
	dup := pk
	dup.ID, dup.AccountID = "0193a5e0-0000-7000-8000-0000000d0002", grace
	if err := db.AddPasskey(ctx, dup, ws, session, "0193a5e0-0000-7000-8000-0000000a0002"); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate credential id = %v", err)
	}
	if err := db.UsePasskey(ctx, pk.ID, 7, []byte(`{"n":1}`), testTime.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	list, err := db.ListPasskeys(ctx, ada)
	if err != nil || len(list) != 1 || list[0].Name != "Laptop" || list[0].SignCount != 7 || !bytes.Equal(list[0].CredentialID, []byte("cred-1")) ||
		string(list[0].Record) != `{"n":1}` || list[0].LastUsedAt == nil || !list[0].LastUsedAt.Equal(testTime.Add(time.Hour)) {
		t.Fatalf("ListPasskeys = %+v, %v", list, err)
	}
	if err := db.RemovePasskey(ctx, grace, pk.ID, ws, session, "0193a5e0-0000-7000-8000-0000000a0003", testTime); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removing someone else's passkey = %v", err)
	}
	if err := db.RemovePasskey(ctx, ada, pk.ID, ws, session, "0193a5e0-0000-7000-8000-0000000a0004", testTime); err != nil {
		t.Fatal(err)
	}
	var audited int
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM account_audit WHERE account_id = $1 AND kind IN ('passkey_added', 'passkey_removed')
		AND credential_id = $2`, ada, pk.ID).Scan(&audited); err != nil || audited != 2 {
		t.Fatalf("audited = %d, %v", audited, err)
	}

	// A challenge works once, before it expires, for its kind and workspace.
	c := AuthChallenge{ID: "0193a5e0-0000-7000-8000-0000000b0001", Kind: "passkey_assertion", WorkspaceID: ws, State: []byte(`{"challenge":"x"}`),
		CreatedAt: testTime, ExpiresAt: testTime.Add(5 * time.Minute)}
	if err := db.SaveAuthChallenge(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UseAuthChallenge(ctx, c.ID, "passkey_registration", ws, testTime); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other kind = %v", err)
	}
	got, err := db.UseAuthChallenge(ctx, c.ID, c.Kind, ws, testTime.Add(time.Minute))
	if err != nil || string(got.State) != `{"challenge":"x"}` || got.AccountID != nil {
		t.Fatalf("UseAuthChallenge = %+v, %v", got, err)
	}
	if _, err := db.UseAuthChallenge(ctx, c.ID, c.Kind, ws, testTime.Add(time.Minute)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second use = %v", err)
	}
	reg := AuthChallenge{ID: "0193a5e0-0000-7000-8000-0000000b0002", Kind: "passkey_registration", WorkspaceID: ws, AccountID: new(ada),
		SessionID: new(session), State: []byte(`{}`), CreatedAt: testTime, ExpiresAt: testTime.Add(5 * time.Minute)}
	if err := db.SaveAuthChallenge(ctx, reg); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UseAuthChallenge(ctx, reg.ID, reg.Kind, ws, testTime.Add(5*time.Minute)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired = %v", err)
	}
	if n, err := db.DeleteExpiredAuthChallenges(ctx, testTime.Add(6*time.Minute)); err != nil || n != 2 {
		t.Fatalf("DeleteExpiredAuthChallenges = %d, %v", n, err)
	}
}
