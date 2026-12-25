package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestItemStatusChangedAt_BackfilledFromTheEventLog(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	if _, err := db.Migrate(ctx, workspaceMigrationsUpTo(t, 97)); err != nil {
		t.Fatalf("Migrate to 0097: %v", err)
	}
	const (
		moved   = "0193a5e0-0000-7000-8000-0000000f9801"
		unmoved = "0193a5e0-0000-7000-8000-0000000f9802"
	)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO actors (id, kind, display_name, status, created_at, updated_at) VALUES ($1, 'agent', 'a', 'active', $2, $2)`, agentID, testTime)
	exec(`INSERT INTO projects (id, key, name, visibility, created_at, updated_at) VALUES ($1, 'AAA', 'A', 'workspace', $2, $2)`, projectA, testTime)
	exec(`INSERT INTO statuses (id, project_id, name_key, category, position, created_at, updated_at) VALUES ($1, $2, 'status.todo', 'todo', 1, $3, $3)`, statusA, projectA, testTime)
	for i, id := range []string{moved, unmoved} {
		exec(`INSERT INTO items (id, project_id, number, title, status_id, rank, created_by, created_at, updated_at) VALUES ($1, $2, $3, 'x', $4, $5, $6, $7, $7)`,
			id, projectA, i+1, statusA, []string{"a0", "a1"}[i], agentID, testTime)
	}
	event := func(n int, typ, subject, payload string, at time.Time) {
		exec(`INSERT INTO events (id, type, schema_version, actor_id, on_behalf_of_actor_id, subject_kind, subject_id, subject_project_id, payload, occurred_at)
			VALUES ($1, $2, 1, $3, $3, 'item', $4, $5, $6::jsonb, $7)`,
			fmt.Sprintf("0193a5e0-0000-7000-8000-0000000f99%02d", n), typ, agentID, subject, projectA, payload, at)
	}
	status := `{"changes": {"status_id": {"from": "a", "to": "b"}}, "version": 2}`
	event(1, "item.updated", moved, status, testTime.Add(time.Hour))
	event(2, "item.updated", moved, status, testTime.Add(2*time.Hour))
	// Later changes that leave the status alone don't count.
	event(3, "item.updated", moved, `{"changes": {"title": {"from": "a", "to": "b"}}, "version": 4}`, testTime.Add(3*time.Hour))
	event(4, "item.updated", unmoved, `{"changes": {"title": {"from": "a", "to": "b"}}, "version": 2}`, testTime.Add(time.Hour))

	if _, err := db.Migrate(ctx, WorkspaceMigrations); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	for id, want := range map[string]time.Time{moved: testTime.Add(2 * time.Hour), unmoved: testTime} {
		var got time.Time
		if err := db.pool.QueryRow(ctx, `SELECT status_changed_at FROM items WHERE id = $1`, id).Scan(&got); err != nil || !got.Equal(want) {
			t.Errorf("%s: status_changed_at = %v, %v; want %v", id, got, err, want)
		}
	}
}
