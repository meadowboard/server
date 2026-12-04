package store

import (
	"context"
	"errors"
	"fmt"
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

func TestEndAllSessions(t *testing.T) {
	ctx := context.Background()
	db := migratedControlPlane(t)
	const ws, other, ada, grace = "0193a5e0-0000-7000-8000-0000000c0011", "0193a5e0-0000-7000-8000-0000000c0012",
		"0193a5e0-0000-7000-8000-0000000c0111", "0193a5e0-0000-7000-8000-0000000c0112"
	insertWorkspace(t, db, ws, "acme", "active")
	insertWorkspace(t, db, other, "other", "active")
	insertAccount(t, db, ada, "ada@example.com")
	insertAccount(t, db, grace, "grace@example.com")
	n := 0
	id := func() string {
		n++
		return fmt.Sprintf("0193a5e0-0000-7000-8000-%012d", n)
	}
	for _, s := range []struct{ account, workspace string }{{ada, ws}, {ada, ws}, {ada, other}, {grace, ws}} {
		sid := id()
		if err := db.CreateSession(ctx, Session{ID: sid, AccountID: s.account, WorkspaceID: s.workspace, CredentialKind: "email_code",
			CreatedAt: testTime, LastSeenAt: testTime, ExpiresAt: testTime.Add(SessionMaximum)}, []byte("hash-"+sid), id()); err != nil {
			t.Fatal(err)
		}
	}
	if ended, err := db.EndAllSessions(ctx, ada, ws, id, testTime); err != nil || ended != 2 {
		t.Fatalf("EndAllSessions = %d, %v", ended, err)
	}
	for _, c := range []struct {
		account, workspace string
		want               int
	}{{ada, ws, 0}, {ada, other, 1}, {grace, ws, 1}} {
		if list, err := db.ListSessions(ctx, c.account, c.workspace, testTime); err != nil || len(list) != c.want {
			t.Fatalf("sessions of %s on %s = %d, %v", c.account, c.workspace, len(list), err)
		}
	}
	var signOuts int
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM account_audit WHERE account_id = $1 AND kind = 'sign_out'`, ada).Scan(&signOuts); err != nil || signOuts != 2 {
		t.Fatalf("sign-outs = %d, %v", signOuts, err)
	}
}
