package store

import (
	"context"
	"io/fs"
	"slices"
	"strconv"
	"testing"
	"testing/fstest"
)

// workspaceMigrationsUpTo returns the workspace migrations numbered up to and
// including last, to set up a database as an earlier release left it.
func workspaceMigrationsUpTo(t *testing.T, last int) fs.FS {
	t.Helper()
	entries, err := fs.ReadDir(WorkspaceMigrations, ".")
	if err != nil {
		t.Fatal(err)
	}
	out := fstest.MapFS{}
	for _, e := range entries {
		n, err := strconv.Atoi(e.Name()[:4])
		if err != nil || n > last {
			continue
		}
		data, err := fs.ReadFile(WorkspaceMigrations, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = &fstest.MapFile{Data: data}
	}
	return out
}

func TestItemRank_ExistingItemsGetARankAndTheIndexIsBuilt(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	if _, err := db.Migrate(ctx, workspaceMigrationsUpTo(t, 3)); err != nil {
		t.Fatalf("Migrate to 0003: %v", err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO actors (id, kind, display_name, status, created_at, updated_at) VALUES ($1, 'agent', 'a', 'active', $2, $2)`, agentID, testTime); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO projects (id, key, name, visibility, created_at, updated_at) VALUES ($1, 'AAA', 'A', 'workspace', $2, $2)`, projectA, testTime); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO statuses (id, project_id, name_key, category, position, created_at, updated_at) VALUES ($1, $2, 'status.todo', 'todo', 1, $3, $3)`, statusA, projectA, testTime); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO items (id, project_id, number, title, status_id, created_by, created_at, updated_at) VALUES ('0193a5e0-0000-7000-8000-0000000f0301', $1, 1, 'old', $2, $3, $4, $4)`, projectA, statusA, agentID, testTime); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO agents (actor_id, owner_actor_id, autonomy_level, created_at, updated_at) VALUES ($1, $1, 'propose', $2, $2)`, agentID, testTime); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Migrate(ctx, WorkspaceMigrations); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	var rank string
	if err := db.pool.QueryRow(ctx, `SELECT rank FROM items`).Scan(&rank); err != nil || rank != "U" {
		t.Fatalf("existing item rank = %q, %v; want U", rank, err)
	}
	var scopes []string
	if err := db.pool.QueryRow(ctx, `SELECT granted_scopes FROM agents`).Scan(&scopes); err != nil || len(scopes) != 0 {
		t.Fatalf("existing agent granted_scopes = %v, %v; want empty", scopes, err)
	}
	var valid bool
	if err := db.pool.QueryRow(ctx, `SELECT indisvalid FROM pg_index WHERE indexrelid = 'items_project_rank'::regclass`).Scan(&valid); err != nil || !valid {
		t.Fatalf("items_project_rank valid = %v, %v", valid, err)
	}
}

func TestItemRank_Constraints(t *testing.T) {
	db := workSchemaDB(t)
	insert := func(id string, number int, rank any) error {
		_, err := db.pool.Exec(context.Background(), `INSERT INTO items (id, project_id, number, title, status_id, rank, created_by, created_at, updated_at)
			VALUES ($1, $2, $3, 'x', $4, $5, $6, $7, $7)`, id, projectA, number, statusA, rank, humanID, testTime)
		return err
	}
	tests := []struct {
		name string
		rank any
		code string
	}{
		{"missing", nil, "23502"},
		{"empty", "", "23514"},
		{"trailing zero", "U0", "23514"},
		{"outside base 62", "U-", "23514"},
		{"valid", "a1", ""},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := insert("0193a5e0-0000-7000-8000-0000000f04"+strconv.Itoa(10+i), 10+i, tt.rank)
			if got := pgCode(err); got != tt.code {
				t.Fatalf("error = %v (code %q), want code %q", err, got, tt.code)
			}
		})
	}
}

func TestItemRank_ComparesByteWise(t *testing.T) {
	db := workSchemaDB(t)
	for i, r := range []string{"b", "Z", "a", "1", "A"} {
		if _, err := db.pool.Exec(context.Background(), `INSERT INTO items (id, project_id, number, title, status_id, rank, created_by, created_at, updated_at)
			VALUES ($1, $2, $3, 'x', $4, $5, $6, $7, $7)`, "0193a5e0-0000-7000-8000-0000000f05"+strconv.Itoa(10+i), projectA, i+1, statusA, r, humanID, testTime); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.pool.Query(context.Background(), `SELECT rank FROM items WHERE project_id = $1 ORDER BY rank, number`, projectA)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	if want := []string{"1", "A", "Z", "a", "b"}; !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}
