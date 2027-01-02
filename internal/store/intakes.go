package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Intake is a way for people outside the workspace to reach a project's
// team (specs/intakes.md).
type Intake struct {
	ID              string
	ProjectID       string
	Kind            string // support or security
	Name            string
	Key             string
	DescriptionMD   string
	Accepting       bool
	HandlerActorIDs []string // sorted
	ReplyName       string   // workspace or person
	RetentionDays   int
	CreatedAt       time.Time
	UpdatedAt       time.Time
	Version         int64
}

const intakeColumns = `n.id::text, n.project_id::text, n.kind, n.name, n.key, n.description_md, n.accepting,
	(SELECT coalesce(array_agg(h.actor_id::text ORDER BY h.actor_id::text), '{}') FROM intake_handlers h WHERE h.intake_id = n.id),
	n.reply_name, n.retention_days, n.created_at, n.updated_at, n.version`

func scanIntake(row pgx.Row) (Intake, error) {
	var n Intake
	err := row.Scan(&n.ID, &n.ProjectID, &n.Kind, &n.Name, &n.Key, &n.DescriptionMD, &n.Accepting, &n.HandlerActorIDs,
		&n.ReplyName, &n.RetentionDays, &n.CreatedAt, &n.UpdatedAt, &n.Version)
	return n, err
}

// readsIntakes reports whether the viewer may read intakes at all: a
// signed-in member who isn't a guest (specs/intakes.md).
func readsIntakes(v Viewer) bool { return v.ActorID != "" && v.Role != "guest" && v.Role != "public" }

// ListIntakes returns the intakes of the projects the viewer can see, by
// name and then id. Guests see none.
func (db *DB) ListIntakes(ctx context.Context, v Viewer) ([]Intake, error) {
	if !readsIntakes(v) {
		return []Intake{}, nil
	}
	q := newVisibility(v)
	rows, err := db.pool.Query(ctx, `SELECT `+intakeColumns+` FROM intakes n JOIN projects p ON p.id = n.project_id
		WHERE `+q.project("p")+` ORDER BY lower(n.name), n.id`, q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list intakes: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Intake, error) { return scanIntake(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list intakes: %w", err)
	}
	return out, nil
}

// LockIntake returns an intake of a project the viewer can see and locks
// it until the transaction ends, or ErrNotFound.
func (tx *Tx) LockIntake(ctx context.Context, v Viewer, id string) (Intake, error) {
	if !readsIntakes(v) {
		return Intake{}, ErrNotFound
	}
	q := newVisibility(v, id)
	n, err := scanIntake(tx.tx.QueryRow(ctx, `SELECT `+intakeColumns+` FROM intakes n
		JOIN projects p ON p.id = n.project_id WHERE n.id = $1 AND `+q.project("p")+` FOR UPDATE OF n`, q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Intake{}, ErrNotFound
	}
	if err != nil {
		return Intake{}, fmt.Errorf("store: lock intake: %w", err)
	}
	return n, nil
}

// InsertIntake stores a new intake with its handlers.
func (tx *Tx) InsertIntake(ctx context.Context, n Intake) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO intakes (id, project_id, kind, name, key, description_md, accepting, reply_name, retention_days,
		created_at, updated_at, version) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		n.ID, n.ProjectID, n.Kind, n.Name, n.Key, n.DescriptionMD, n.Accepting, n.ReplyName, n.RetentionDays, n.CreatedAt, n.UpdatedAt, max(n.Version, 1))
	if err != nil {
		return fmt.Errorf("store: insert intake: %w", err)
	}
	return tx.setIntakeHandlers(ctx, n.ID, n.HandlerActorIDs)
}

func (tx *Tx) setIntakeHandlers(ctx context.Context, id string, actors []string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM intake_handlers WHERE intake_id = $1`, id); err != nil {
		return fmt.Errorf("store: intake handlers: %w", err)
	}
	for _, a := range actors {
		if _, err := tx.tx.Exec(ctx, `INSERT INTO intake_handlers (intake_id, actor_id) VALUES ($1, $2)`, id, a); err != nil {
			return fmt.Errorf("store: intake handlers: %w", err)
		}
	}
	return nil
}

// UpdateIntake stores an intake's name, key, description, whether it
// accepts submissions, its handlers, reply name and retention, and returns
// its new version.
func (tx *Tx) UpdateIntake(ctx context.Context, n Intake, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE intakes SET name = $2, key = $3, description_md = $4, accepting = $5, reply_name = $6,
		retention_days = $7, updated_at = $8, version = version + 1 WHERE id = $1 RETURNING version`,
		n.ID, n.Name, n.Key, n.DescriptionMD, n.Accepting, n.ReplyName, n.RetentionDays, at).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("store: update intake: %w", err)
	}
	return version, tx.setIntakeHandlers(ctx, n.ID, n.HandlerActorIDs)
}

// DeleteIntake deletes an intake with its handlers.
func (tx *Tx) DeleteIntake(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM intakes WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: delete intake: %w", err)
	}
	return nil
}

// IntakeNameTaken reports whether another intake has the name, compared
// case-insensitively.
func (tx *Tx) IntakeNameTaken(ctx context.Context, name, exceptID string) (bool, error) {
	var taken bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM intakes WHERE lower(name) = lower($1) AND id <> $2::uuid)`,
		name, nullUUID(exceptID)).Scan(&taken)
	if err != nil {
		return false, fmt.Errorf("store: intake name taken: %w", err)
	}
	return taken, nil
}

// IntakeKeyTaken reports whether another intake has the key.
func (tx *Tx) IntakeKeyTaken(ctx context.Context, key, exceptID string) (bool, error) {
	var taken bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM intakes WHERE key = $1 AND id <> $2::uuid)`, key, nullUUID(exceptID)).Scan(&taken)
	if err != nil {
		return false, fmt.Errorf("store: intake key taken: %w", err)
	}
	return taken, nil
}

// CountIntakes returns how many intakes the workspace has.
func (tx *Tx) CountIntakes(ctx context.Context) (int, error) {
	var n int
	if err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM intakes`).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count intakes: %w", err)
	}
	return n, nil
}
