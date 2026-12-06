package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MinPostgresMajor is the oldest PostgreSQL major version Meadowboard
// supports. Open refuses older servers.
const MinPostgresMajor = 16

// DB is a connection pool to one PostgreSQL database: the control-plane
// database or a single workspace database.
type DB struct {
	pool *pgxpool.Pool
}

// Tx is a database transaction. Store methods that must write atomically
// (for example a change together with its audit event and outbox row) take
// a *Tx. It is only valid inside the function passed to DB.InTx.
type Tx struct {
	tx pgx.Tx
}

// Open connects to the database at dsn, checks that it is reachable and that
// the server is a supported PostgreSQL version.
func Open(ctx context.Context, dsn string) (*DB, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("store: parse connection string: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("store: create pool: %w", err)
	}
	db := &DB{pool: pool}

	num, err := db.serverVersionNum(ctx)
	if err != nil {
		pool.Close()
		return nil, err
	}
	if err := checkServerVersion(num); err != nil {
		pool.Close()
		return nil, err
	}
	return db, nil
}

// Close closes every connection in the pool.
func (db *DB) Close() {
	db.pool.Close()
}

// ServerMajorVersion returns the major version of the PostgreSQL server,
// for example 17.
func (db *DB) ServerMajorVersion(ctx context.Context) (int, error) {
	num, err := db.serverVersionNum(ctx)
	if err != nil {
		return 0, err
	}
	return num / 10000, nil
}

func (db *DB) serverVersionNum(ctx context.Context) (int, error) {
	var num int
	err := db.pool.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&num)
	if err != nil {
		return 0, fmt.Errorf("store: read server version: %w", err)
	}
	return num, nil
}

func checkServerVersion(num int) error {
	if major := num / 10000; major < MinPostgresMajor {
		return fmt.Errorf("store: PostgreSQL %d is not supported; the minimum is %d", major, MinPostgresMajor)
	}
	return nil
}

// InTx runs fn in a transaction. The transaction commits if fn returns nil
// and rolls back if fn returns an error or panics; a panic is re-raised
// after the rollback.
func (db *DB) InTx(ctx context.Context, fn func(*Tx) error) (err error) {
	ptx, err := db.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("store: begin transaction: %w", err)
	}
	defer func() {
		if p := recover(); p != nil {
			_ = ptx.Rollback(context.WithoutCancel(ctx))
			panic(p)
		}
	}()

	if err := fn(&Tx{tx: ptx}); err != nil {
		if rbErr := ptx.Rollback(context.WithoutCancel(ctx)); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			return errors.Join(err, fmt.Errorf("store: roll back: %w", rbErr))
		}
		return err
	}
	if err := ptx.Commit(ctx); err != nil {
		return fmt.Errorf("store: commit: %w", err)
	}
	return nil
}

// Ping checks that the database is reachable.
func (db *DB) Ping(ctx context.Context) error {
	if err := db.pool.Ping(ctx); err != nil {
		return fmt.Errorf("store: ping: %w", err)
	}
	return nil
}

// Savepoint runs fn in a savepoint of the transaction. When fn returns an
// error, everything it wrote is rolled back and the transaction can go on;
// otherwise its writes are kept.
func (tx *Tx) Savepoint(ctx context.Context, fn func(*Tx) error) error {
	sp, err := tx.tx.Begin(ctx)
	if err != nil {
		return fmt.Errorf("store: savepoint: %w", err)
	}
	if err := fn(&Tx{tx: sp}); err != nil {
		if rbErr := sp.Rollback(context.WithoutCancel(ctx)); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			return errors.Join(err, fmt.Errorf("store: roll back to savepoint: %w", rbErr))
		}
		return err
	}
	if err := sp.Commit(ctx); err != nil {
		return fmt.Errorf("store: release savepoint: %w", err)
	}
	return nil
}
