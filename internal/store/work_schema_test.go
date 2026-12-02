package store

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

const (
	projectA = "0193a5e0-0000-7000-8000-0000000f0001"
	projectB = "0193a5e0-0000-7000-8000-0000000f0002"
	statusA  = "0193a5e0-0000-7000-8000-0000000f0101"
	statusB  = "0193a5e0-0000-7000-8000-0000000f0102"
)

func TestWorkSchema_ItemStatusMustBelongToTheItemsProject(t *testing.T) {
	db := workSchemaDB(t)

	err := insertItem(db, "0193a5e0-0000-7000-8000-0000000f0201", projectA, 1, statusB, "Wrong status")
	if code := pgCode(err); code != "23503" {
		t.Fatalf("err = %v, want a foreign key violation", err)
	}
	if err := insertItem(db, "0193a5e0-0000-7000-8000-0000000f0202", projectA, 1, statusA, "Right status"); err != nil {
		t.Fatalf("insert item with its own project's status: %v", err)
	}
}

func TestWorkSchema_ItemNumbersAreUniquePerProject(t *testing.T) {
	db := workSchemaDB(t)

	if err := insertItem(db, "0193a5e0-0000-7000-8000-0000000f0211", projectA, 1, statusA, "First"); err != nil {
		t.Fatalf("first item: %v", err)
	}
	if err := insertItem(db, "0193a5e0-0000-7000-8000-0000000f0212", projectB, 1, statusB, "Same number, other project"); err != nil {
		t.Fatalf("item 1 in another project: %v", err)
	}
	err := insertItem(db, "0193a5e0-0000-7000-8000-0000000f0213", projectA, 1, statusA, "Duplicate")
	if !isUniqueViolation(err) {
		t.Fatalf("err = %v, want a unique violation", err)
	}
}

func TestWorkSchema_RejectsInvalidValues(t *testing.T) {
	ctx := context.Background()
	db := workSchemaDB(t)

	tests := []struct {
		name string
		sql  string
		args []any
	}{
		{"lower-case project key", `INSERT INTO projects (id, key, name, visibility, created_at, updated_at) VALUES ('0193a5e0-0000-7000-8000-0000000f0003', 'mdw', 'x', 'workspace', $1, $1)`, []any{testTime}},
		{"unknown visibility", `INSERT INTO projects (id, key, name, visibility, created_at, updated_at) VALUES ('0193a5e0-0000-7000-8000-0000000f0003', 'MDW', 'x', 'secret', $1, $1)`, []any{testTime}},
		{"unknown status category", `INSERT INTO statuses (id, project_id, name_key, category, position, created_at, updated_at) VALUES ('0193a5e0-0000-7000-8000-0000000f0103', $2, 'x', 'blocked', 9, $1, $1)`, []any{testTime, projectA}},
		{"priority above 4", `INSERT INTO items (id, project_id, number, title, status_id, priority, rank, created_by, created_at, updated_at) VALUES ('0193a5e0-0000-7000-8000-0000000f0221', $2, 5, 'x', $3, 5, 'a0', $4, $1, $1)`, []any{testTime, projectA, statusA, humanID}},
		{"empty title", `INSERT INTO items (id, project_id, number, title, status_id, rank, created_by, created_at, updated_at) VALUES ('0193a5e0-0000-7000-8000-0000000f0222', $2, 6, '', $3, 'a0', $4, $1, $1)`, []any{testTime, projectA, statusA, humanID}},
		{"title over 500 characters", `INSERT INTO items (id, project_id, number, title, status_id, rank, created_by, created_at, updated_at) VALUES ('0193a5e0-0000-7000-8000-0000000f0223', $2, 7, repeat('é', 501), $3, 'a0', $4, $1, $1)`, []any{testTime, projectA, statusA, humanID}},
		{"cycle ending before it starts", `INSERT INTO cycles (id, project_id, name, starts_on, ends_on, created_at, updated_at) VALUES ('0193a5e0-0000-7000-8000-0000000f0301', $2, 'x', '2027-02-01', '2027-01-01', $1, $1)`, []any{testTime, projectA}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := db.pool.Exec(ctx, tt.sql, tt.args...); pgCode(err) != "23514" {
				t.Fatalf("err = %v, want a check violation", err)
			}
		})
	}
}

func TestWorkSchema_ItemCannotLinkToItself(t *testing.T) {
	ctx := context.Background()
	db := workSchemaDB(t)
	item := "0193a5e0-0000-7000-8000-0000000f0231"
	if err := insertItem(db, item, projectA, 1, statusA, "Self"); err != nil {
		t.Fatalf("insert item: %v", err)
	}

	_, err := db.pool.Exec(ctx, `INSERT INTO item_links (from_item_id, to_item_id, kind, created_at) VALUES ($1, $1, 'blocks', $2)`, item, testTime)
	if pgCode(err) != "23514" {
		t.Fatalf("err = %v, want a check violation", err)
	}
}

// workSchemaDB returns a migrated workspace database with two projects that
// have one status each.
func workSchemaDB(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db := migratedWorkspace(t)
	for _, p := range []struct{ id, key, status string }{{projectA, "AAA", statusA}, {projectB, "BBB", statusB}} {
		if _, err := db.pool.Exec(ctx, `INSERT INTO projects (id, key, name, visibility, created_at, updated_at) VALUES ($1, $2, $2, 'workspace', $3, $3)`, p.id, p.key, testTime); err != nil {
			t.Fatalf("insert project: %v", err)
		}
		if _, err := db.pool.Exec(ctx, `INSERT INTO statuses (id, project_id, name_key, category, position, created_at, updated_at) VALUES ($1, $2, 'status.todo', 'todo', 1, $3, $3)`, p.status, p.id, testTime); err != nil {
			t.Fatalf("insert status: %v", err)
		}
	}
	return db
}

func insertItem(db *DB, id, project string, number int, status, title string) error {
	_, err := db.pool.Exec(context.Background(), `INSERT INTO items (id, project_id, number, title, status_id, rank, created_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, 'a0', $6, $7, $7)`, id, project, number, title, status, humanID, testTime)
	return err
}

func pgCode(err error) string {
	var pgErr *pgconn.PgError
	if asPgError(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}
