package storetest

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TablesWith returns the tables of the database with a row that holds the
// text in any column, to prove that nothing keeps a copy of it.
func TablesWith(t *testing.T, dsn, text string) []string {
	t.Helper()
	ctx := context.Background()
	conn := open(t, dsn)
	var found []string
	for _, table := range texts(t, conn, `SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY tablename`) {
		var n int
		if err := conn.QueryRow(ctx, fmt.Sprintf(`SELECT count(*) FROM %s t WHERE t::text LIKE $1`, pgx.Identifier{table}.Sanitize()), "%"+text+"%").Scan(&n); err != nil {
			t.Fatalf("storetest: search %s: %v", table, err)
		}
		if n > 0 {
			found = append(found, fmt.Sprintf("%s (%d)", table, n))
		}
	}
	return found
}

// EventsWithoutText returns what an erasure must not change in the events
// up to seq.
func EventsWithoutText(t *testing.T, dsn string, seq int64) []string {
	t.Helper()
	return texts(t, open(t, dsn), `SELECT (to_jsonb(e) - 'payload' - 'evidence' - 'erased_at')::text FROM events e WHERE seq <= $1 ORDER BY seq`, seq)
}

func open(t *testing.T, dsn string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatalf("storetest: connect: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func texts(t *testing.T, conn *pgx.Conn, query string, args ...any) []string {
	t.Helper()
	rows, err := conn.Query(context.Background(), query, args...)
	if err != nil {
		t.Fatalf("storetest: %v", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("storetest: %v", err)
	}
	return out
}
