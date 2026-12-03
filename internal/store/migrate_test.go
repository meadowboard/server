package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

func TestLoadMigrations(t *testing.T) {
	tests := []struct {
		name    string
		files   fstest.MapFS
		want    []int
		wantErr string
	}{
		{
			name:  "sorts by version and ignores other files",
			files: fstest.MapFS{"0002_b.sql": sqlFile("SELECT 2"), "0001_a.sql": sqlFile("SELECT 1"), "README.md": sqlFile("x")},
			want:  []int{1, 2},
		},
		{name: "empty set", files: fstest.MapFS{}, want: nil},
		{
			name:    "rejects a gap",
			files:   fstest.MapFS{"0001_a.sql": sqlFile("SELECT 1"), "0003_c.sql": sqlFile("SELECT 3")},
			wantErr: "expected version 2",
		},
		{
			name:    "rejects a duplicate version",
			files:   fstest.MapFS{"0001_a.sql": sqlFile("SELECT 1"), "0001_b.sql": sqlFile("SELECT 1")},
			wantErr: "expected version 2",
		},
		{
			name:    "rejects a bad file name",
			files:   fstest.MapFS{"1_a.sql": sqlFile("SELECT 1")},
			wantErr: "invalid migration file name",
		},
		{
			name:    "rejects an empty migration",
			files:   fstest.MapFS{"0001_a.sql": sqlFile("  \n")},
			wantErr: "is empty",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := loadMigrations(tt.files)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("loadMigrations: %v", err)
			}
			var versions []int
			for _, m := range got {
				versions = append(versions, m.Version)
			}
			if !slices.Equal(versions, tt.want) {
				t.Fatalf("versions = %v, want %v", versions, tt.want)
			}
		})
	}
}

func TestLoadMigrations_ReadsNoTransactionDirective(t *testing.T) {
	got, err := loadMigrations(fstest.MapFS{
		"0001_a.sql": sqlFile("CREATE TABLE a (id int)"),
		"0002_b.sql": sqlFile("-- meadowboard:no-transaction\nCREATE INDEX CONCURRENTLY a_id ON a (id)"),
	})
	if err != nil {
		t.Fatalf("loadMigrations: %v", err)
	}
	if got[0].NoTransaction || !got[1].NoTransaction {
		t.Fatalf("NoTransaction = %v, %v; want false, true", got[0].NoTransaction, got[1].NoTransaction)
	}
}

func TestMigrate_AppliesPendingMigrationsInOrder(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	src := fstest.MapFS{
		"0001_create_a.sql": sqlFile("CREATE TABLE a (id int PRIMARY KEY)"),
		"0002_add_b.sql":    sqlFile("ALTER TABLE a ADD COLUMN b text"),
	}

	applied, err := db.Migrate(ctx, src)
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if !slices.Equal(applied, []int{1, 2}) {
		t.Fatalf("applied = %v, want [1 2]", applied)
	}
	if got := appliedVersions(t, db); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("recorded versions = %v, want [1 2]", got)
	}
	mustExec(t, db, "INSERT INTO a (id, b) VALUES (1, 'x')")
}

func TestMigrate_IsIdempotent(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	src := fstest.MapFS{"0001_create_a.sql": sqlFile("CREATE TABLE a (id int)")}

	if _, err := db.Migrate(ctx, src); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	applied, err := db.Migrate(ctx, src)
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if len(applied) != 0 {
		t.Fatalf("second run applied %v, want nothing", applied)
	}
}

func TestMigrate_AppliesOnlyNewMigrations(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	src := fstest.MapFS{"0001_create_a.sql": sqlFile("CREATE TABLE a (id int)")}
	if _, err := db.Migrate(ctx, src); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	mustExec(t, db, "INSERT INTO a (id) VALUES (1)")

	src["0002_add_b.sql"] = sqlFile("ALTER TABLE a ADD COLUMN b text NOT NULL DEFAULT 'kept'")
	applied, err := db.Migrate(ctx, src)
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if !slices.Equal(applied, []int{2}) {
		t.Fatalf("applied = %v, want [2]", applied)
	}
	var b string
	if err := db.pool.QueryRow(ctx, "SELECT b FROM a WHERE id = 1").Scan(&b); err != nil || b != "kept" {
		t.Fatalf("existing row: b = %q, err = %v; want the data to survive", b, err)
	}
}

func TestMigrate_RollsBackAFailingMigrationAndKeepsEarlierOnes(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	src := fstest.MapFS{
		"0001_create_a.sql": sqlFile("CREATE TABLE a (id int)"),
		"0002_broken.sql":   sqlFile("CREATE TABLE b (id int); SELECT * FROM missing_table"),
	}

	applied, err := db.Migrate(ctx, src)
	if err == nil || !strings.Contains(err.Error(), "0002_broken.sql") {
		t.Fatalf("error = %v, want it to name 0002_broken.sql", err)
	}
	if !slices.Equal(applied, []int{1}) {
		t.Fatalf("applied = %v, want [1]", applied)
	}
	if got := appliedVersions(t, db); !slices.Equal(got, []int{1}) {
		t.Fatalf("recorded versions = %v, want [1]", got)
	}
	var exists bool
	if err := db.pool.QueryRow(ctx, "SELECT to_regclass('b') IS NOT NULL").Scan(&exists); err != nil || exists {
		t.Fatalf("table b exists = %v (err %v), want the failed migration rolled back", exists, err)
	}
}

func TestMigrate_RunsNoTransactionMigrationsOutsideATransaction(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	src := fstest.MapFS{
		"0001_create_a.sql": sqlFile("CREATE TABLE a (id int)"),
		"0002_index_a.sql":  sqlFile("-- meadowboard:no-transaction\nCREATE INDEX CONCURRENTLY a_id ON a (id)"),
	}

	if _, err := db.Migrate(ctx, src); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if got := appliedVersions(t, db); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("recorded versions = %v, want [1 2]", got)
	}
}

func TestMigrate_RejectsAnEditedMigration(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	if _, err := db.Migrate(ctx, fstest.MapFS{"0001_create_a.sql": sqlFile("CREATE TABLE a (id int)")}); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	_, err := db.Migrate(ctx, fstest.MapFS{"0001_create_a.sql": sqlFile("CREATE TABLE a (id bigint)")})
	if err == nil || !strings.Contains(err.Error(), "changed after it was applied") {
		t.Fatalf("error = %v, want a checksum mismatch", err)
	}
}

func TestMigrate_RejectsADatabaseNewerThanTheMigrations(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	src := fstest.MapFS{
		"0001_create_a.sql": sqlFile("CREATE TABLE a (id int)"),
		"0002_add_b.sql":    sqlFile("ALTER TABLE a ADD COLUMN b text"),
	}
	if _, err := db.Migrate(ctx, src); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	delete(src, "0002_add_b.sql")
	_, err := db.Migrate(ctx, src)
	if err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("error = %v, want a database-is-newer error", err)
	}
}

func TestMigrate_ConcurrentRunsApplyEachMigrationOnce(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	src := fstest.MapFS{
		"0001_create_a.sql": sqlFile("CREATE TABLE a (id int)"),
		"0002_add_b.sql":    sqlFile("ALTER TABLE a ADD COLUMN b text"),
	}

	const runs = 4
	var wg sync.WaitGroup
	errs := make([]error, runs)
	counts := make([]int, runs)
	for i := range runs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			applied, err := db.Migrate(ctx, src)
			errs[i], counts[i] = err, len(applied)
		}()
	}
	wg.Wait()

	total := 0
	for i := range runs {
		if errs[i] != nil {
			t.Fatalf("run %d: %v", i, errs[i])
		}
		total += counts[i]
	}
	if total != 2 {
		t.Fatalf("migrations applied across runs = %d, want 2", total)
	}
}

func sqlFile(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

func appliedVersions(t *testing.T, db *DB) []int {
	t.Helper()
	rows, err := db.pool.Query(context.Background(), "SELECT version FROM schema_migrations ORDER BY version")
	if err != nil {
		t.Fatalf("read schema_migrations: %v", err)
	}
	defer rows.Close()
	var got []int
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got = append(got, v)
	}
	return got
}

func mustExec(t *testing.T, db *DB, sql string) {
	t.Helper()
	if _, err := db.pool.Exec(context.Background(), sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func TestCheckSchema_ReportsAPendingMigration(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	src := fstest.MapFS{"0001_create_a.sql": sqlFile("CREATE TABLE a (id int)")}

	if err := db.CheckSchema(ctx, src); !errors.Is(err, ErrSchemaNotCurrent) {
		t.Fatalf("never migrated: err = %v, want ErrSchemaNotCurrent", err)
	}
	if _, err := db.Migrate(ctx, src); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := db.CheckSchema(ctx, src); err != nil {
		t.Fatalf("current schema: %v", err)
	}
	src["0002_add_b.sql"] = sqlFile("ALTER TABLE a ADD COLUMN b text")
	if err := db.CheckSchema(ctx, src); !errors.Is(err, ErrSchemaNotCurrent) {
		t.Fatalf("pending migration: err = %v, want ErrSchemaNotCurrent", err)
	}
}
