package store

import (
	"context"
	"testing"
)

func TestSupervisionSchema_TablesExist(t *testing.T) {
	ctx := context.Background()
	db := migratedWorkspace(t)
	for _, table := range []string{"agents", "apps", "oauth_clients", "tokens", "comments", "attachments", "custom_field_values", "proposals"} {
		var exists bool
		if err := db.pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil || !exists {
			t.Errorf("table %s exists = %v (err %v), want it created", table, exists, err)
		}
	}
}

func TestSupervisionSchema_RejectsInvalidValues(t *testing.T) {
	ctx := context.Background()
	db := workSchemaDB(t)
	item := "0193a5e0-0000-7000-8000-0000000f0401"
	if err := insertItem(db, item, projectA, 1, statusA, "Item"); err != nil {
		t.Fatalf("insert item: %v", err)
	}

	tests := []struct {
		name string
		sql  string
		args []any
	}{
		{"unknown autonomy level", `INSERT INTO agents (actor_id, owner_actor_id, autonomy_level, created_at, updated_at) VALUES ($2, $3, 'yolo', $1, $1)`, []any{testTime, agentID, humanID}},
		{"token expiring before it is created", `INSERT INTO tokens (id, actor_id, token_hash, scopes, created_at, expires_at) VALUES ('0193a5e0-0000-7000-8000-0000000f0501', $2, '\x01', '{items:read}', $1, $1)`, []any{testTime, agentID}},
		{"attachment with a non-http url", `INSERT INTO attachments (id, item_id, url, name, created_by, created_at) VALUES ('0193a5e0-0000-7000-8000-0000000f0601', $2, 'javascript:alert(1)', 'x', $3, $1)`, []any{testTime, item, humanID}},
		{"approved proposal without a reviewer", `INSERT INTO proposals (id, project_id, proposer_actor_id, on_behalf_of_actor_id, mutation_name, mutation_version, mutation_args, status, created_at, updated_at) VALUES ('0193a5e0-0000-7000-8000-0000000f0701', (SELECT id FROM projects LIMIT 1), $2, $3, 'createItem', 1, '{}', 'approved', $1, $1)`, []any{testTime, agentID, humanID}},
		{"open proposal with a reviewer", `INSERT INTO proposals (id, project_id, proposer_actor_id, on_behalf_of_actor_id, mutation_name, mutation_version, mutation_args, status, reviewed_by, reviewed_at, created_at, updated_at) VALUES ('0193a5e0-0000-7000-8000-0000000f0702', (SELECT id FROM projects LIMIT 1), $2, $3, 'createItem', 1, '{}', 'open', $3, $1, $1, $1)`, []any{testTime, agentID, humanID}},
		{"empty comment", `INSERT INTO comments (id, item_id, author_actor_id, on_behalf_of_actor_id, body_md, created_at, updated_at) VALUES ('0193a5e0-0000-7000-8000-0000000f0801', $2, $3, $3, '', $1, $1)`, []any{testTime, item, humanID}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := db.pool.Exec(ctx, tt.sql, tt.args...); pgCode(err) != "23514" {
				t.Fatalf("err = %v, want a check violation", err)
			}
		})
	}
}
