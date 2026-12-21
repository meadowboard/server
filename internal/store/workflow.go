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
	rows, err := tx.tx.Query(ctx, `SELECT id::text, project_id::text, name_key, name, category, position, wip_limit, version
		FROM statuses WHERE project_id = $1 ORDER BY position, id FOR UPDATE`, projectID)
	if err != nil {
		return nil, fmt.Errorf("store: project statuses: %w", err)
	}
	statuses, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Status, error) {
		var s Status
		err := r.Scan(&s.ID, &s.ProjectID, &s.NameKey, &s.Name, &s.Category, &s.Position, &s.WIPLimit, &s.Version)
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
	WIPLimit **int // a nil inner pointer removes the limit
}

// UpdateStatus changes a status and bumps its version.
func (tx *Tx) UpdateStatus(ctx context.Context, id string, c StatusChanges, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE statuses SET
			name = coalesce($2, name), name_key = CASE WHEN $2::text IS NULL THEN name_key END,
			category = coalesce($3, category), position = coalesce($4, position),
			wip_limit = CASE WHEN $6 THEN $7::integer ELSE wip_limit END,
			updated_at = $5, version = version + 1
		WHERE id = $1 RETURNING version`, id, c.Name, c.Category, c.Position, at, c.WIPLimit != nil, limitArg(c.WIPLimit)).Scan(&version)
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
	l, err := scanLabel(tx.tx.QueryRow(ctx, `SELECT `+labelColumns+` FROM labels WHERE id = $1 FOR UPDATE`, id))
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

// SetLabelParent moves a label into a group, or out of one with nil, and
// bumps its version.
func (tx *Tx) SetLabelParent(ctx context.Context, id string, parent *string, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE labels SET parent_label_id = $2, updated_at = $3, version = version + 1 WHERE id = $1 RETURNING version`,
		id, parent, at).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("store: set label parent: %w", err)
	}
	return version, nil
}

// LabelGroupUse reports whether a label has labels in its group, and
// whether any item carries it.
func (tx *Tx) LabelGroupUse(ctx context.Context, id string) (hasChildren, applied bool, err error) {
	err = tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM labels WHERE parent_label_id = $1),
		EXISTS (SELECT 1 FROM item_labels WHERE label_id = $1)`, id).Scan(&hasChildren, &applied)
	if err != nil {
		return false, false, fmt.Errorf("store: read label group use: %w", err)
	}
	return hasChildren, applied, nil
}

// LabelParents returns the group of each given label that is in one,
// and the ids of the given labels that are groups themselves.
func (tx *Tx) LabelParents(ctx context.Context, ids []string) (parents map[string]string, groups []string, err error) {
	parents = map[string]string{}
	rows, err := tx.tx.Query(ctx, `SELECT l.id::text, coalesce(l.parent_label_id::text, ''), EXISTS (SELECT 1 FROM labels c WHERE c.parent_label_id = l.id)
		FROM labels l WHERE l.id = ANY($1::uuid[]) ORDER BY l.id`, ids)
	if err != nil {
		return nil, nil, fmt.Errorf("store: read label parents: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, parent string
		var group bool
		if err := rows.Scan(&id, &parent, &group); err != nil {
			return nil, nil, fmt.Errorf("store: read label parents: %w", err)
		}
		if parent != "" {
			parents[id] = parent
		}
		if group {
			groups = append(groups, id)
		}
	}
	return parents, groups, rows.Err()
}

// ItemLabelsInGroup returns the labels of a group that an item carries.
func (tx *Tx) ItemLabelsInGroup(ctx context.Context, itemID, groupID string) ([]string, error) {
	rows, err := tx.tx.Query(ctx, `SELECT il.label_id::text FROM item_labels il JOIN labels l ON l.id = il.label_id
		WHERE il.item_id = $1 AND l.parent_label_id = $2 ORDER BY il.label_id`, itemID, groupID)
	if err != nil {
		return nil, fmt.Errorf("store: read item labels in group: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: read item labels in group: %w", err)
	}
	return ids, nil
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
	c, err := scanCycle(tx.tx.QueryRow(ctx, `SELECT `+cycleColumns+` FROM cycles WHERE id = $1 FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Cycle{}, ErrNotFound
	}
	if err != nil {
		return Cycle{}, fmt.Errorf("store: lock cycle: %w", err)
	}
	return c, nil
}

// UpdateCycle replaces a cycle's name, dates and goal.
func (tx *Tx) UpdateCycle(ctx context.Context, c Cycle, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE cycles SET name = $2, starts_on = $3, ends_on = $4, goal = $6, updated_at = $5, version = version + 1 WHERE id = $1 RETURNING version`,
		c.ID, c.Name, c.StartsOn, c.EndsOn, at, c.Goal).Scan(&version)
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

// limitArg is the new limit of a StatusChanges.WIPLimit, or nil.
func limitArg(l **int) *int {
	if l == nil {
		return nil
	}
	return *l
}
