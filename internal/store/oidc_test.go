package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestOIDCProvidersAndCredentials(t *testing.T) {
	ctx := context.Background()
	db := migratedControlPlane(t)
	const ws, ada, grace = "0193a5e0-0000-7000-8000-0000000c0001", "0193a5e0-0000-7000-8000-0000000c0101", "0193a5e0-0000-7000-8000-0000000c0102"
	insertWorkspace(t, db, ws, "acme", "active")
	insertAccount(t, db, ada, "ada@example.com")
	insertAccount(t, db, grace, "grace@example.com")

	// A deployment provider is keyed by its issuer and keeps its id.
	p := OIDCProvider{ID: "0193a5e0-0000-7000-8000-0000000e0001", Name: "Company SSO", Issuer: "https://sso.example.com", ClientID: "meadowboard"}
	id, err := db.UpsertDeploymentOIDCProvider(ctx, p, testTime)
	if err != nil || id != p.ID {
		t.Fatalf("first upsert = %q, %v", id, err)
	}
	again := p
	again.ID = "0193a5e0-0000-7000-8000-0000000e0002"
	if id, err = db.UpsertDeploymentOIDCProvider(ctx, again, testTime); err != nil || id != p.ID {
		t.Fatalf("unchanged upsert = %q, %v", id, err)
	}
	again.Name = "SSO"
	if id, err = db.UpsertDeploymentOIDCProvider(ctx, again, testTime.Add(time.Hour)); err != nil || id != p.ID {
		t.Fatalf("renaming upsert = %q, %v", id, err)
	}
	var name string
	if err := db.pool.QueryRow(ctx, `SELECT name FROM oidc_providers WHERE id = $1`, p.ID).Scan(&name); err != nil || name != "SSO" {
		t.Fatalf("name = %q, %v", name, err)
	}

	// A subject links to one account; linking is audited.
	if _, _, err := db.GetAccountByOIDCSubject(ctx, p.ID, "sub-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown subject = %v", err)
	}
	c := OIDCCredential{ID: "0193a5e0-0000-7000-8000-0000000d0001", AccountID: ada, ProviderID: p.ID, Subject: "sub-1", CreatedAt: testTime}
	if err := db.AddOIDCCredential(ctx, c, ws, "", "0193a5e0-0000-7000-8000-0000000a0001"); err != nil {
		t.Fatal(err)
	}
	dup := c
	dup.ID, dup.AccountID = "0193a5e0-0000-7000-8000-0000000d0002", grace
	if err := db.AddOIDCCredential(ctx, dup, ws, "0193a5e0-0000-7000-8000-0000000f0001", "0193a5e0-0000-7000-8000-0000000a0002"); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("subject linked twice = %v", err)
	}
	acc, credID, err := db.GetAccountByOIDCSubject(ctx, p.ID, "sub-1")
	if err != nil || acc.ID != ada || acc.Email != "ada@example.com" || credID != c.ID {
		t.Fatalf("GetAccountByOIDCSubject = %+v %q, %v", acc, credID, err)
	}
	if err := db.UseOIDCCredential(ctx, c.ID, testTime.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var used time.Time
	var audited int
	if err := db.pool.QueryRow(ctx, `SELECT last_used_at FROM account_credentials WHERE id = $1`, c.ID).Scan(&used); err != nil || !used.Equal(testTime.Add(time.Hour)) {
		t.Fatalf("last_used_at = %v, %v", used, err)
	}
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM account_audit WHERE account_id = $1 AND kind = 'oidc_linked' AND method = 'oidc'
		AND credential_id = $2 AND session_id IS NULL`, ada, c.ID).Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("audited = %d, %v", audited, err)
	}

	// An OIDC challenge may name the account that links a provider.
	ch := AuthChallenge{ID: "0193a5e0-0000-7000-8000-0000000b0001", Kind: "oidc", WorkspaceID: ws, AccountID: new(ada),
		SessionID: new("0193a5e0-0000-7000-8000-0000000f0001"), State: []byte(`{}`), CreatedAt: testTime, ExpiresAt: testTime.Add(10 * time.Minute)}
	if err := db.SaveAuthChallenge(ctx, ch); err != nil {
		t.Fatal(err)
	}
	if got, err := db.UseAuthChallenge(ctx, ch.ID, "oidc", ws, testTime); err != nil || got.AccountID == nil || *got.AccountID != ada {
		t.Fatalf("UseAuthChallenge = %+v, %v", got, err)
	}
}
