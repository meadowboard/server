package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// MutationResult is the stored outcome of a submitted mutation.
type MutationResult struct {
	ClientMutationID string
	ActorID          string
	Name             string
	Version          int
	Status           string // applied, proposed, conflict or rejected
	Seq              int64
	ProposalID       string
	ReasonKey        string
	Detail           string
	HTTPStatus       int
	Current          json.RawMessage
	SubjectID        string // the item or document a conflict is about, if any
	CreatedAt        time.Time
}

const mutationResultColumns = `client_mutation_id::text, actor_id::text, name, version, status, coalesce(seq, 0),
	coalesce(proposal_id::text, ''), coalesce(reason_key, ''), coalesce(detail, ''), http_status, current_values, created_at`

func scanMutationResult(row pgx.Row) (MutationResult, error) {
	var r MutationResult
	err := row.Scan(&r.ClientMutationID, &r.ActorID, &r.Name, &r.Version, &r.Status, &r.Seq,
		&r.ProposalID, &r.ReasonKey, &r.Detail, &r.HTTPStatus, &r.Current, &r.CreatedAt)
	return r, err
}

// GetMutationResult returns the stored result of a mutation, or
// ErrNotFound.
func (db *DB) GetMutationResult(ctx context.Context, clientMutationID string) (MutationResult, error) {
	r, err := scanMutationResult(db.pool.QueryRow(ctx, `SELECT `+mutationResultColumns+` FROM mutation_results WHERE client_mutation_id = $1`, clientMutationID))
	if errors.Is(err, pgx.ErrNoRows) {
		return MutationResult{}, ErrNotFound
	}
	if err != nil {
		return MutationResult{}, fmt.Errorf("store: get mutation result: %w", err)
	}
	return r, nil
}

// ErrDuplicateMutation means a result for the client_mutation_id was
// stored concurrently.
var ErrDuplicateMutation = errors.New("store: mutation result already stored")

// InsertMutationResult stores a mutation's result.
func (tx *Tx) InsertMutationResult(ctx context.Context, r MutationResult) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO mutation_results (client_mutation_id, actor_id, name, version, status, seq, proposal_id,
			reason_key, detail, http_status, current_values, created_at, subject_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		r.ClientMutationID, r.ActorID, r.Name, r.Version, r.Status, nullIfZero(r.Seq), nullIfEmpty(r.ProposalID),
		nullIfEmpty(r.ReasonKey), nullIfEmpty(r.Detail), r.HTTPStatus, nullJSON(r.Current), r.CreatedAt, nullIfEmpty(r.SubjectID))
	if isUniqueViolation(err) {
		return ErrDuplicateMutation
	}
	if err != nil {
		return fmt.Errorf("store: insert mutation result: %w", err)
	}
	return nil
}

func nullIfZero(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}

// LastSeq returns the seq of the newest event, or 0.
func (tx *Tx) LastSeq(ctx context.Context) (int64, error) {
	var seq int64
	if err := tx.tx.QueryRow(ctx, `SELECT coalesce(max(seq), 0) FROM events`).Scan(&seq); err != nil {
		return 0, fmt.Errorf("store: last seq: %w", err)
	}
	return seq, nil
}

// ProjectKeyTaken reports whether any project, archived or not, uses key.
func (tx *Tx) ProjectKeyTaken(ctx context.Context, key string) (bool, error) {
	var taken bool
	if err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM projects WHERE key = $1)`, key).Scan(&taken); err != nil {
		return false, fmt.Errorf("store: project key taken: %w", err)
	}
	return taken, nil
}

// EntityIDTaken reports whether id is already used by a row of table.
// table must be one of the tables whose ids clients generate.
func (tx *Tx) EntityIDTaken(ctx context.Context, table, id string) (bool, error) {
	switch table {
	case "projects", "items", "statuses", "labels", "cycles", "releases", "teams", "views", "comments", "attachments", "proposals", "actors", "change_sets", "fields", "automations", "project_updates", "item_templates", "initiatives", "documents", "worklogs", "project_links", "item_criteria", "intakes", "requests", "request_messages", "request_notes", "held_submissions":
	default:
		return false, fmt.Errorf("store: EntityIDTaken: unknown table %q", table)
	}
	var taken bool
	if err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+table+` WHERE id = $1)`, id).Scan(&taken); err != nil {
		return false, fmt.Errorf("store: entity id taken: %w", err)
	}
	return taken, nil
}

// LockMutation serialises transactions that handle the same
// client_mutation_id until the transaction ends, so a mutation that is
// resent while it is still running waits and then finds its result.
func (tx *Tx) LockMutation(ctx context.Context, clientMutationID string) error {
	if _, err := tx.tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "mutation:"+clientMutationID); err != nil {
		return fmt.Errorf("store: lock mutation: %w", err)
	}
	return nil
}

// GetMutationResult returns the stored result of a mutation inside the
// transaction, or ErrNotFound.
func (tx *Tx) GetMutationResult(ctx context.Context, clientMutationID string) (MutationResult, error) {
	r, err := scanMutationResult(tx.tx.QueryRow(ctx, `SELECT `+mutationResultColumns+` FROM mutation_results WHERE client_mutation_id = $1`, clientMutationID))
	if errors.Is(err, pgx.ErrNoRows) {
		return MutationResult{}, ErrNotFound
	}
	if err != nil {
		return MutationResult{}, fmt.Errorf("store: get mutation result: %w", err)
	}
	return r, nil
}
