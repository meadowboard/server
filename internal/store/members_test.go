package store

import (
	"context"
	"slices"
	"testing"
	"time"
)

func TestListWorkspaceMembers(t *testing.T) {
	ctx := context.Background()
	db := migratedControlPlane(t)
	const ws, other = "0193a5e0-0000-7000-8000-0000000000c1", "0193a5e0-0000-7000-8000-0000000000c2"
	insertWorkspace(t, db, ws, "acme", "active")
	insertWorkspace(t, db, other, "other", "active")
	accounts := []struct{ id, email, role string }{
		{"0193a5e0-0000-7000-8000-0000000000d1", "ada@example.org", "owner"},
		{"0193a5e0-0000-7000-8000-0000000000d2", "grace@example.org", "guest"},
		{"0193a5e0-0000-7000-8000-0000000000d3", "alan@example.org", "member"},
	}
	for i, a := range accounts {
		insertAccount(t, db, a.id, a.email)
		if _, err := db.pool.Exec(ctx, `INSERT INTO workspace_members (workspace_id, account_id, role, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $4)`, ws, a.id, a.role, testTime.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO workspace_members (workspace_id, account_id, role, created_at, updated_at)
		VALUES ($1, $2, 'owner', $3, $3)`, other, accounts[1].id, testTime); err != nil {
		t.Fatal(err)
	}

	emails := func(role string, limit int) []string {
		t.Helper()
		var out []string
		var after *MemberCursor
		for range 10 {
			page, err := db.ListWorkspaceMembers(ctx, ws, role, after, limit)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range page {
				out = append(out, m.Email+":"+m.Role)
			}
			if len(page) < limit {
				return out
			}
			last := page[len(page)-1]
			after = &MemberCursor{JoinedAt: last.JoinedAt, AccountID: last.AccountID}
		}
		t.Fatal("listing did not end")
		return nil
	}
	want := []string{"ada@example.org:owner", "grace@example.org:guest", "alan@example.org:member"}
	for _, limit := range []int{1, 2, 10} {
		if got := emails("", limit); !slices.Equal(got, want) {
			t.Fatalf("limit %d: got %q, want %q", limit, got, want)
		}
	}
	if got := emails("guest", 10); !slices.Equal(got, []string{"grace@example.org:guest"}) {
		t.Fatalf("guests = %q", got)
	}
}
