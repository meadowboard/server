package store

import (
	"context"
	"testing"
)

func TestEraseAccount(t *testing.T) {
	ctx := context.Background()
	db := migratedControlPlane(t)
	const (
		acme, home = "0193a5e0-0000-7000-8000-0000000c0001", "0193a5e0-0000-7000-8000-0000000c0002"
		kai, mo    = "0193a5e0-0000-7000-8000-0000000c0103", "0193a5e0-0000-7000-8000-0000000c0104"
	)
	insertWorkspace(t, db, acme, "acme", "active")
	insertWorkspace(t, db, home, "home", "active")
	insertAccount(t, db, kai, "kai@example.com")
	insertAccount(t, db, mo, "mo@example.com")
	if err := db.AddMember(ctx, home, kai, "member", 5, testTime); err != nil {
		t.Fatal(err)
	}
	for i, a := range []struct{ account, email, ws string }{{kai, "Kai@example.com", acme}, {kai, "kai@example.com", home}, {mo, "mo@example.com", acme}} {
		id := "0193a5e0-0000-7000-8000-0000000c020" + string(rune('0'+i))
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO email_codes (id, email, workspace_id, code_hash, created_at, expires_at) VALUES ($1, $2, $3, '\x00', $4, $4)`, []any{id, a.email, a.ws, testTime}},
			{`INSERT INTO account_audit (id, account_id, workspace_id, kind, created_at) VALUES ($1, $2, $3, 'sign_in', $4)`, []any{id, a.account, a.ws, testTime}},
		} {
			if _, err := db.pool.Exec(ctx, q.sql, q.args...); err != nil {
				t.Fatal(err)
			}
		}
	}
	left := func(want int, query string, args ...any) {
		t.Helper()
		var n int
		if err := db.pool.QueryRow(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Fatalf("%s %v = %d, want %d", query, args, n, want)
		}
	}
	const codes, audit, accounts = `SELECT count(*) FROM email_codes WHERE email = $1`, `SELECT count(*) FROM account_audit WHERE account_id = $1`, `SELECT count(*) FROM accounts WHERE id = $1`

	// Kai is still a member elsewhere, so only this workspace's data goes.
	if err := db.EraseAccount(ctx, acme, kai); err != nil {
		t.Fatal(err)
	}
	left(1, accounts, kai)
	left(1, codes, "kai@example.com")
	left(1, audit, kai)
	left(1, codes, "mo@example.com")

	// After leaving the last workspace, the account goes too.
	if err := db.ApplyMemberChange(ctx, home, kai, "", 6, testTime); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.EraseAccount(ctx, home, kai); err != nil {
			t.Fatal(err)
		}
	}
	left(0, accounts, kai)
	left(0, codes, "kai@example.com")
	left(0, audit, kai)
	left(1, accounts, mo)

	// A membership that arrives late doesn't fail on the missing account.
	if err := db.AddMember(ctx, home, kai, "member", 7, testTime); err != nil {
		t.Fatal(err)
	}
}
