package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestEmailCodesAndSessions(t *testing.T) {
	ctx := context.Background()
	db := migratedControlPlane(t)
	const ws, ada = "0193a5e0-0000-7000-8000-0000000c0001", "0193a5e0-0000-7000-8000-0000000c0101"
	insertWorkspace(t, db, ws, "acme", "active")
	insertAccount(t, db, ada, "ada@example.com")

	acc, err := db.GetAccountByEmail(ctx, "ADA@example.com")
	if err != nil || acc.ID != ada || acc.Locale == "" {
		t.Fatalf("GetAccountByEmail = %+v, %v", acc, err)
	}
	if _, err := db.GetAccountByEmail(ctx, "nobody@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown = %v", err)
	}

	hash := func(s string) []byte { return []byte("hash-" + s) }
	save := func(id, code string, at time.Time) {
		t.Helper()
		if err := db.SaveEmailCode(ctx, EmailCode{ID: id, Email: "ada@example.com", WorkspaceID: ws, CodeHash: hash(code), CreatedAt: at, ExpiresAt: at.Add(10 * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	use := func(code string, at time.Time) bool {
		t.Helper()
		ok, err := db.UseEmailCode(ctx, "Ada@Example.com", ws, hash(code), at)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	save("0193a5e0-0000-7000-8000-0000000e0001", "one", testTime)
	save("0193a5e0-0000-7000-8000-0000000e0002", "two", testTime.Add(time.Minute))
	if use("one", testTime.Add(2*time.Minute)) {
		t.Fatal("a replaced code worked")
	}
	if !use("two", testTime.Add(2*time.Minute)) || use("two", testTime.Add(2*time.Minute)) {
		t.Fatal("the code didn't work exactly once")
	}
	save("0193a5e0-0000-7000-8000-0000000e0003", "three", testTime.Add(3*time.Minute))
	for range EmailCodeAttempts {
		use("wrong", testTime.Add(4*time.Minute))
	}
	if use("three", testTime.Add(4*time.Minute)) {
		t.Fatal("the code worked after too many wrong guesses")
	}
	save("0193a5e0-0000-7000-8000-0000000e0004", "four", testTime.Add(5*time.Minute))
	if use("four", testTime.Add(15*time.Minute)) {
		t.Fatal("an expired code worked")
	}
	if n, err := db.CountEmailCodesSince(ctx, "ADA@example.com", testTime.Add(time.Minute)); err != nil || n != 3 {
		t.Fatalf("codes since = %d, %v", n, err)
	}

	s := Session{ID: "0193a5e0-0000-7000-8000-0000000d0001", AccountID: ada, WorkspaceID: ws, CredentialKind: "email_code",
		CreatedAt: testTime, LastSeenAt: testTime, ExpiresAt: testTime.Add(SessionMaximum)}
	if err := db.CreateSession(ctx, s, []byte("token-hash"), "0193a5e0-0000-7000-8000-0000000a0001"); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetSessionByHash(ctx, []byte("token-hash"), testTime.Add(20*24*time.Hour))
	if err != nil || got.ID != s.ID || got.WorkspaceID != ws {
		t.Fatalf("GetSessionByHash = %+v, %v", got, err)
	}
	// Used on day 20, so it lives past day 30.
	if _, err := db.GetSessionByHash(ctx, []byte("token-hash"), testTime.Add(45*24*time.Hour)); err != nil {
		t.Fatalf("on day 45: %v", err)
	}
	if list, err := db.ListSessions(ctx, ada, ws, testTime.Add(46*24*time.Hour)); err != nil || len(list) != 1 {
		t.Fatalf("ListSessions = %+v, %v", list, err)
	}
	if _, err := db.GetSessionByHash(ctx, []byte("token-hash"), testTime.Add(76*24*time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after 31 idle days: %v", err)
	}
	if err := db.EndSession(ctx, ada, ws, s.ID, "0193a5e0-0000-7000-8000-0000000a0002", testTime); err != nil {
		t.Fatal(err)
	}
	if err := db.EndSession(ctx, ada, ws, s.ID, "0193a5e0-0000-7000-8000-0000000a0003", testTime); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ending twice: %v", err)
	}
	var audits int
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM account_audit WHERE account_id = $1`, ada).Scan(&audits); err != nil || audits != 2 {
		t.Fatalf("audit rows = %d, %v", audits, err)
	}
}
