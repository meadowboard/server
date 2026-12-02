package store

import (
	"context"
	"errors"
	"testing"

	"github.com/meadowboard/server/internal/store/storetest"
)

func TestMain(m *testing.M) { storetest.Main(m) }

func TestCheckServerVersion(t *testing.T) {
	tests := []struct {
		name    string
		num     int
		wantErr bool
	}{
		{name: "rejects 15", num: 150012, wantErr: true},
		{name: "accepts the minimum", num: 160000},
		{name: "accepts 17", num: 170006},
		{name: "accepts 19", num: 190001},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkServerVersion(tt.num)
			if (err != nil) != tt.wantErr {
				t.Fatalf("checkServerVersion(%d) error = %v, wantErr %v", tt.num, err, tt.wantErr)
			}
		})
	}
}

func TestOpen_ConnectsToSupportedServer(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)

	major, err := db.ServerMajorVersion(ctx)
	if err != nil {
		t.Fatalf("ServerMajorVersion: %v", err)
	}
	if major < MinPostgresMajor {
		t.Fatalf("server major version = %d, want >= %d", major, MinPostgresMajor)
	}
}

func TestOpen_FailsWhenDatabaseIsUnreachable(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, "postgres://nobody:nothing@127.0.0.1:1/none?sslmode=disable&connect_timeout=2")
	if err == nil {
		db.Close()
		t.Fatal("Open succeeded, want an error")
	}
}

func TestInTx_CommitsWhenFnSucceeds(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	createProbeTable(t, db)

	err := db.InTx(ctx, func(tx *Tx) error {
		return tx.exec(ctx, "INSERT INTO probe (v) VALUES ($1)", "committed")
	})
	if err != nil {
		t.Fatalf("InTx: %v", err)
	}
	if got := countProbeRows(t, db); got != 1 {
		t.Fatalf("rows after commit = %d, want 1", got)
	}
}

func TestInTx_RollsBackWhenFnFails(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	createProbeTable(t, db)
	errBoom := errors.New("boom")

	err := db.InTx(ctx, func(tx *Tx) error {
		if err := tx.exec(ctx, "INSERT INTO probe (v) VALUES ($1)", "rolled back"); err != nil {
			return err
		}
		return errBoom
	})
	if !errors.Is(err, errBoom) {
		t.Fatalf("InTx error = %v, want %v", err, errBoom)
	}
	if got := countProbeRows(t, db); got != 0 {
		t.Fatalf("rows after rollback = %d, want 0", got)
	}
}

func TestInTx_RollsBackAndRepanicsWhenFnPanics(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	createProbeTable(t, db)

	func() {
		defer func() {
			if r := recover(); r != "boom" {
				t.Fatalf("recovered %v, want the original panic", r)
			}
		}()
		_ = db.InTx(ctx, func(tx *Tx) error {
			if err := tx.exec(ctx, "INSERT INTO probe (v) VALUES ($1)", "rolled back"); err != nil {
				return err
			}
			panic("boom")
		})
	}()

	if got := countProbeRows(t, db); got != 0 {
		t.Fatalf("rows after panic = %d, want 0", got)
	}
}

func openTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(context.Background(), storetest.NewDatabase(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(db.Close)
	return db
}

func createProbeTable(t *testing.T, db *DB) {
	t.Helper()
	if _, err := db.pool.Exec(context.Background(), "CREATE TABLE probe (v text NOT NULL)"); err != nil {
		t.Fatalf("create probe table: %v", err)
	}
}

func countProbeRows(t *testing.T, db *DB) int {
	t.Helper()
	var n int
	if err := db.pool.QueryRow(context.Background(), "SELECT count(*) FROM probe").Scan(&n); err != nil {
		t.Fatalf("count probe rows: %v", err)
	}
	return n
}

// exec runs a statement inside the transaction. It exists only for tests
// until the store grows real write methods.
func (tx *Tx) exec(ctx context.Context, sql string, args ...any) error {
	_, err := tx.tx.Exec(ctx, sql, args...)
	return err
}
