package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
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

func TestWorkspaceOIDCProviders(t *testing.T) {
	ctx := context.Background()
	db := migratedControlPlane(t)
	const ws, other = "0193a5e0-0000-7000-8000-0000000c0001", "0193a5e0-0000-7000-8000-0000000c0002"
	const actor, ada = "0193a5e0-0000-7000-8000-0000000c0a01", "0193a5e0-0000-7000-8000-0000000c0101"
	insertWorkspace(t, db, ws, "acme", "active")
	insertWorkspace(t, db, other, "globex", "active")
	insertAccount(t, db, ada, "ada@example.com")
	deployment := OIDCProvider{ID: "0193a5e0-0000-7000-8000-0000000e0001", Name: "Company SSO", Issuer: "https://sso.example.com", ClientID: "mb"}
	if _, err := db.UpsertDeploymentOIDCProvider(ctx, deployment, testTime); err != nil {
		t.Fatal(err)
	}
	wsID, otherID := ws, other
	change := func(n int, secret bool) OIDCProviderChange {
		return OIDCProviderChange{AuditID: fmt.Sprintf("0193a5e0-0000-7000-8000-0000000aa%03d", n), ActorID: actor, SecretChanged: secret, At: testTime.Add(time.Duration(n) * time.Minute)}
	}
	p := StoredOIDCProvider{OIDCProvider: OIDCProvider{ID: "0193a5e0-0000-7000-8000-0000000e0101", Name: "Acme IdP", Issuer: "https://idp.acme.example", ClientID: "meadowboard"},
		WorkspaceID: &wsID, SecretRef: "v1.k.sealed"}

	// The deployment's issuer is taken; a workspace may add others up to its limit.
	taken := p
	taken.Issuer = deployment.Issuer
	if _, err := db.AddWorkspaceOIDCProvider(ctx, taken, 20, change(1, true)); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("deployment issuer = %v", err)
	}
	added, err := db.AddWorkspaceOIDCProvider(ctx, p, 20, change(2, true))
	if err != nil || !added.CreatedAt.Equal(testTime.Add(2*time.Minute)) {
		t.Fatalf("add = %+v, %v", added, err)
	}
	if _, err := db.AddWorkspaceOIDCProvider(ctx, StoredOIDCProvider{OIDCProvider: OIDCProvider{ID: "0193a5e0-0000-7000-8000-0000000e0102", Name: "Again",
		Issuer: p.Issuer, ClientID: "x"}, WorkspaceID: &wsID, SecretRef: OIDCSecretNone}, 20, change(3, false)); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("same issuer twice = %v", err)
	}
	if _, err := db.AddWorkspaceOIDCProvider(ctx, StoredOIDCProvider{OIDCProvider: OIDCProvider{ID: "0193a5e0-0000-7000-8000-0000000e0103", Name: "Second",
		Issuer: "https://idp2.acme.example", ClientID: "x"}, WorkspaceID: &wsID, SecretRef: OIDCSecretNone}, 1, change(4, false)); !errors.Is(err, ErrLimitReached) {
		t.Fatalf("over the limit = %v", err)
	}
	// Another workspace may use the same issuer.
	theirs := StoredOIDCProvider{OIDCProvider: OIDCProvider{ID: "0193a5e0-0000-7000-8000-0000000e0201", Name: "Globex", Issuer: p.Issuer, ClientID: "g"},
		WorkspaceID: &otherID, SecretRef: OIDCSecretNone}
	if _, err := db.AddWorkspaceOIDCProvider(ctx, theirs, 20, change(5, false)); err != nil {
		t.Fatal(err)
	}

	list, err := db.ListOIDCProviders(ctx, ws)
	if err != nil || len(list) != 2 || list[0].ID != p.ID || list[0].SecretRef != "v1.k.sealed" || list[1].ID != deployment.ID || list[1].WorkspaceID != nil {
		t.Fatalf("list = %+v, %v", list, err)
	}
	got, err := db.GetOIDCProvider(ctx, theirs.ID)
	if err != nil || got.WorkspaceID == nil || *got.WorkspaceID != other {
		t.Fatalf("get = %+v, %v", got, err)
	}

	// Updating checks the workspace and the issuer.
	upd := p
	upd.Name, upd.SecretRef = "Acme", OIDCSecretNone
	if _, err := db.UpdateWorkspaceOIDCProvider(ctx, StoredOIDCProvider{OIDCProvider: theirs.OIDCProvider, WorkspaceID: &wsID, SecretRef: OIDCSecretNone}, change(6, false)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update another workspace's = %v", err)
	}
	upd.Issuer = deployment.Issuer
	if _, err := db.UpdateWorkspaceOIDCProvider(ctx, upd, change(7, true)); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("update to a taken issuer = %v", err)
	}
	upd.Issuer = p.Issuer
	saved, err := db.UpdateWorkspaceOIDCProvider(ctx, upd, change(8, true))
	if err != nil || saved.Name != "Acme" || saved.SecretRef != OIDCSecretNone || !saved.UpdatedAt.Equal(testTime.Add(8*time.Minute)) || !saved.CreatedAt.Equal(added.CreatedAt) {
		t.Fatalf("update = %+v, %v", saved, err)
	}

	// Removing takes the accounts' links with it.
	if err := db.AddOIDCCredential(ctx, OIDCCredential{ID: "0193a5e0-0000-7000-8000-0000000d0001", AccountID: ada, ProviderID: p.ID, Subject: "s", CreatedAt: testTime}, ws, "", "0193a5e0-0000-7000-8000-0000000a0001"); err != nil {
		t.Fatal(err)
	}
	if err := db.RemoveWorkspaceOIDCProvider(ctx, other, p.ID, change(9, false)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("remove from another workspace = %v", err)
	}
	if err := db.RemoveWorkspaceOIDCProvider(ctx, ws, p.ID, change(10, true)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.GetAccountByOIDCSubject(ctx, p.ID, "s"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("link after removal = %v", err)
	}

	// Every successful change is audited, never with the secret.
	rows, err := db.pool.Query(ctx, `SELECT kind || ' ' || name || ' ' || secret_changed::text FROM oidc_provider_audit WHERE workspace_id = $1 ORDER BY created_at`, ws)
	if err != nil {
		t.Fatal(err)
	}
	audit, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if want := []string{"added Acme IdP true", "updated Acme true", "removed Acme true"}; err != nil || !slices.Equal(audit, want) {
		t.Fatalf("audit = %q, %v; want %q", audit, err, want)
	}
}
