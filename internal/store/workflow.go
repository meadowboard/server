package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ProjectStatuses returns a project's statuses by position, locked until
// the transaction ends.
func (tx *Tx) ProjectStatuses(ctx context.Context, projectID string) ([]Status, error) {
	rows, err := tx.tx.Query(ctx, `SELECT id::text, project_id::text, name_key, name, category, position, version
		FROM statuses WHERE project_id = $1 ORDER BY position, id FOR UPDATE`, projectID)
	if err != nil {
		return nil, fmt.Errorf("store: project statuses: %w", err)
	}
	statuses, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Status, error) {
		var s Status
		err := r.Scan(&s.ID, &s.ProjectID, &s.NameKey, &s.Name, &s.Category, &s.Position, &s.Version)
		return s, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: project statuses: %w", err)
	}
	return statuses, nil
}

// StatusChanges are the fields of a status to change. Nil fields stay.
type StatusChanges struct {
	Name     *string // a custom name; it also clears name_key
	Category *string
	Position *int
}

// UpdateStatus changes a status and bumps its version.
func (tx *Tx) UpdateStatus(ctx context.Context, id string, c StatusChanges, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE statuses SET
			name = coalesce($2, name), name_key = CASE WHEN $2::text IS NULL THEN name_key END,
			category = coalesce($3, category), position = coalesce($4, position),
			updated_at = $5, version = version + 1
		WHERE id = $1 RETURNING version`, id, c.Name, c.Category, c.Position, at).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("store: update status: %w", err)
	}
	return version, nil
}

// ItemsWithStatus returns the ids of the items with a status, locked
// until the transaction ends.
func (tx *Tx) ItemsWithStatus(ctx context.Context, statusID string) ([]string, error) {
	rows, err := tx.tx.Query(ctx, `SELECT id::text FROM items WHERE status_id = $1 ORDER BY id FOR UPDATE`, statusID)
	if err != nil {
		return nil, fmt.Errorf("store: items with status: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: items with status: %w", err)
	}
	return ids, nil
}

// DeleteStatus deletes a status no item uses any more.
func (tx *Tx) DeleteStatus(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM statuses WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: delete status: %w", err)
	}
	return nil
}

// LockLabel returns a label and locks it until the transaction ends, or
// ErrNotFound.
func (tx *Tx) LockLabel(ctx context.Context, id string) (Label, error) {
	var l Label
	err := tx.tx.QueryRow(ctx, `SELECT id::text, project_id::text, name, color_token, description, version FROM labels WHERE id = $1 FOR UPDATE`, id).
		Scan(&l.ID, &l.ProjectID, &l.Name, &l.ColorToken, &l.Description, &l.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return Label{}, ErrNotFound
	}
	if err != nil {
		return Label{}, fmt.Errorf("store: lock label: %w", err)
	}
	return l, nil
}

// LabelNameTaken reports whether another label of the project has the
// name, compared case-insensitively.
func (tx *Tx) LabelNameTaken(ctx context.Context, projectID, name, exceptID string) (bool, error) {
	var taken bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM labels WHERE project_id = $1 AND lower(name) = lower($2) AND id <> $3::uuid)`,
		projectID, name, nullUUID(exceptID)).Scan(&taken)
	if err != nil {
		return false, fmt.Errorf("store: label name taken: %w", err)
	}
	return taken, nil
}

// UpdateLabel changes a label's name, colour and description (nil keeps
// one).
func (tx *Tx) UpdateLabel(ctx context.Context, id string, name, color, description *string, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE labels SET name = coalesce($2, name), color_token = coalesce($3, color_token),
		description = coalesce($5, description), updated_at = $4, version = version + 1 WHERE id = $1 RETURNING version`, id, name, color, at, description).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("store: update label: %w", err)
	}
	return version, nil
}

// DeleteLabel deletes a label and removes it from every item.
func (tx *Tx) DeleteLabel(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM labels WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: delete label: %w", err)
	}
	return nil
}

// LockCycle returns a cycle and locks it until the transaction ends, or
// ErrNotFound.
func (tx *Tx) LockCycle(ctx context.Context, id string) (Cycle, error) {
	var c Cycle
	err := tx.tx.QueryRow(ctx, `SELECT id::text, project_id::text, name, starts_on, ends_on, version FROM cycles WHERE id = $1 FOR UPDATE`, id).
		Scan(&c.ID, &c.ProjectID, &c.Name, &c.StartsOn, &c.EndsOn, &c.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return Cycle{}, ErrNotFound
	}
	if err != nil {
		return Cycle{}, fmt.Errorf("store: lock cycle: %w", err)
	}
	return c, nil
}

// UpdateCycle replaces a cycle's name and dates.
func (tx *Tx) UpdateCycle(ctx context.Context, c Cycle, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE cycles SET name = $2, starts_on = $3, ends_on = $4, updated_at = $5, version = version + 1 WHERE id = $1 RETURNING version`,
		c.ID, c.Name, c.StartsOn, c.EndsOn, at).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("store: update cycle: %w", err)
	}
	return version, nil
}

// DeleteCycle clears a cycle from every item and deletes it. Item
// versions don't change: cycle.deleted implies the clearing.
func (tx *Tx) DeleteCycle(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE items SET cycle_id = NULL WHERE cycle_id = $1`, id); err != nil {
		return fmt.Errorf("store: delete cycle: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `DELETE FROM cycles WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: delete cycle: %w", err)
	}
	return nil
}

func nullUUID(id string) any {
	if id == "" {
		return "00000000-0000-0000-0000-000000000000"
	}
	return id
}
