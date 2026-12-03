package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Migration is one forward-only schema change.
//
// Migration files are named NNNN_description.sql, numbered from 0001 with
// no gaps. A file whose first line is "-- meadowboard:no-transaction" runs
// outside a transaction (needed for CREATE INDEX CONCURRENTLY); keep such a
// migration to a single, idempotent statement (for example CREATE INDEX
// CONCURRENTLY IF NOT EXISTS), because it is retried if the process stops
// before the migration is recorded. Every other migration runs in its own
// transaction together with the row that records it.
type Migration struct {
	Version       int
	Name          string
	SQL           string
	Checksum      string
	NoTransaction bool
}

const noTransactionDirective = "-- meadowboard:no-transaction"

// migrationLockKey is the advisory lock that serialises migration runs
// against one database. The value is arbitrary but must never change.
const migrationLockKey int64 = 0x6d62_6d69_6772_6174 // "mbmigrat"

var migrationFileName = regexp.MustCompile(`^(\d{4})_[a-z0-9_]+\.sql$`)

// loadMigrations reads every *.sql file in the root of src, validates the
// numbering and returns the migrations in order.
func loadMigrations(src fs.FS) ([]Migration, error) {
	entries, err := fs.ReadDir(src, ".")
	if err != nil {
		return nil, fmt.Errorf("store: read migrations: %w", err)
	}
	var migrations []Migration
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		m := migrationFileName.FindStringSubmatch(e.Name())
		if m == nil {
			return nil, fmt.Errorf("store: invalid migration file name %q (want NNNN_description.sql)", e.Name())
		}
		version, _ := strconv.Atoi(m[1])
		data, err := fs.ReadFile(src, e.Name())
		if err != nil {
			return nil, fmt.Errorf("store: read migration %s: %w", e.Name(), err)
		}
		sql := string(data)
		if strings.TrimSpace(sql) == "" {
			return nil, fmt.Errorf("store: migration %s is empty", e.Name())
		}
		sum := sha256.Sum256(data)
		migrations = append(migrations, Migration{
			Version:       version,
			Name:          e.Name(),
			SQL:           sql,
			Checksum:      hex.EncodeToString(sum[:]),
			NoTransaction: strings.HasPrefix(sql, noTransactionDirective+"\n"),
		})
	}
	slices.SortFunc(migrations, func(a, b Migration) int { return a.Version - b.Version })
	for i, m := range migrations {
		if m.Version != i+1 {
			return nil, fmt.Errorf("store: migration %s: expected version %d; versions must start at 1 with no gaps or duplicates", m.Name, i+1)
		}
	}
	return migrations, nil
}

// Migrate applies every migration in src that the database does not have
// yet, in order, and returns the versions it applied.
//
// Runs against the same database are serialised with an advisory lock, so
// several server instances can start at once. Migrate refuses to run when
// an applied migration's file has changed, or when the database has a
// migration that src does not know (it was migrated by a newer release).
// If a migration fails, the ones before it stay applied and the error
// names the failing file.
func (db *DB) Migrate(ctx context.Context, src fs.FS) (applied []int, err error) {
	migrations, err := loadMigrations(src)
	if err != nil {
		return nil, err
	}

	conn, err := db.pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("store: acquire connection: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLockKey); err != nil {
		return nil, fmt.Errorf("store: take migration lock: %w", err)
	}
	defer func() {
		if _, uerr := conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", migrationLockKey); uerr != nil {
			err = errors.Join(err, fmt.Errorf("store: release migration lock: %w", uerr))
		}
	}()

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    integer PRIMARY KEY,
		name       text NOT NULL,
		checksum   text NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`); err != nil {
		return nil, fmt.Errorf("store: create schema_migrations: %w", err)
	}

	done, err := readAppliedMigrations(ctx, conn.Conn())
	if err != nil {
		return nil, err
	}
	known := make(map[int]Migration, len(migrations))
	for _, m := range migrations {
		known[m.Version] = m
	}
	for version, checksum := range done {
		m, ok := known[version]
		if !ok {
			return nil, fmt.Errorf("store: database has migration %d, which this release does not know; it was migrated by a newer release", version)
		}
		if m.Checksum != checksum {
			return nil, fmt.Errorf("store: migration %s changed after it was applied; add a new migration instead of editing an applied one", m.Name)
		}
	}

	for _, m := range migrations {
		if _, ok := done[m.Version]; ok {
			continue
		}
		if err := applyMigration(ctx, conn.Conn(), m); err != nil {
			return applied, fmt.Errorf("store: apply migration %s: %w", m.Name, err)
		}
		applied = append(applied, m.Version)
	}
	return applied, nil
}

// ErrSchemaNotCurrent means a database's applied migrations differ from
// the ones this release ships.
var ErrSchemaNotCurrent = errors.New("store: database schema is not current")

// CheckSchema reports whether the database has exactly the migrations in
// src applied, with unchanged files. It returns an error wrapping
// ErrSchemaNotCurrent when a migration is pending, unknown or changed, so
// a server never works on a schema it was not built for.
func (db *DB) CheckSchema(ctx context.Context, src fs.FS) error {
	migrations, err := loadMigrations(src)
	if err != nil {
		return err
	}
	conn, err := db.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("store: acquire connection: %w", err)
	}
	defer conn.Release()
	var exists bool
	if err := conn.QueryRow(ctx, "SELECT to_regclass('schema_migrations') IS NOT NULL").Scan(&exists); err != nil {
		return fmt.Errorf("store: check schema: %w", err)
	}
	done := map[int]string{}
	if exists {
		if done, err = readAppliedMigrations(ctx, conn.Conn()); err != nil {
			return err
		}
	}
	if len(done) != len(migrations) {
		return fmt.Errorf("%w: %d of %d migrations applied", ErrSchemaNotCurrent, len(done), len(migrations))
	}
	for _, m := range migrations {
		if done[m.Version] != m.Checksum {
			return fmt.Errorf("%w: migration %s is missing or changed", ErrSchemaNotCurrent, m.Name)
		}
	}
	return nil
}

func readAppliedMigrations(ctx context.Context, conn *pgx.Conn) (map[int]string, error) {
	rows, err := conn.Query(ctx, "SELECT version, checksum FROM schema_migrations")
	if err != nil {
		return nil, fmt.Errorf("store: read schema_migrations: %w", err)
	}
	done := make(map[int]string)
	var version int
	var checksum string
	_, err = pgx.ForEachRow(rows, []any{&version, &checksum}, func() error {
		done[version] = checksum
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("store: read schema_migrations: %w", err)
	}
	return done, nil
}

const recordMigration = "INSERT INTO schema_migrations (version, name, checksum) VALUES ($1, $2, $3)"

func applyMigration(ctx context.Context, conn *pgx.Conn, m Migration) error {
	if m.NoTransaction {
		// The simple protocol sends the statement as is, outside any
		// implicit transaction block.
		if _, err := conn.Exec(ctx, m.SQL, pgx.QueryExecModeSimpleProtocol); err != nil {
			return err
		}
		_, err := conn.Exec(ctx, recordMigration, m.Version, m.Name, m.Checksum)
		return err
	}
	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, m.SQL, pgx.QueryExecModeSimpleProtocol); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, recordMigration, m.Version, m.Name, m.Checksum)
		return err
	})
}
