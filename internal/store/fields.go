package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// FieldOption is a choice of a select or multi_select field.
type FieldOption struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// Field is a custom field defined in the workspace (specs/fields.md).
type Field struct {
	ID         string
	ProjectID  *string // nil for a workspace-wide field
	Key        string
	Name       string
	Type       string
	Options    []FieldOption
	Position   int
	ArchivedAt *time.Time
	Version    int64
}

const fieldColumns = `f.id::text, f.project_id::text, f.key, f.name, f.type, f.options, f.position, f.archived_at, f.version`

func scanField(r pgx.Row) (Field, error) {
	var f Field
	var options []byte
	if err := r.Scan(&f.ID, &f.ProjectID, &f.Key, &f.Name, &f.Type, &options, &f.Position, &f.ArchivedAt, &f.Version); err != nil {
		return Field{}, err
	}
	if err := json.Unmarshal(options, &f.Options); err != nil {
		return Field{}, err
	}
	if f.Options == nil {
		f.Options = []FieldOption{}
	}
	return f, nil
}

// ListFields returns the workspace-wide fields and the fields of the
// projects the viewer can see, archived ones included, workspace-wide
// first, then by project and position.
func (db *DB) ListFields(ctx context.Context, v Viewer) ([]Field, error) {
	q := newVisibility(v)
	rows, err := db.pool.Query(ctx, `SELECT `+fieldColumns+` FROM fields f LEFT JOIN projects p ON p.id = f.project_id
		WHERE f.project_id IS NULL OR `+q.project("p")+`
		ORDER BY f.project_id NULLS FIRST, f.position, f.id`, q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list fields: %w", err)
	}
	fields, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Field, error) { return scanField(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list fields: %w", err)
	}
	return fields, nil
}

// LockField locks a field, or returns ErrNotFound.
func (tx *Tx) LockField(ctx context.Context, id string) (Field, error) {
	f, err := scanField(tx.tx.QueryRow(ctx, `SELECT `+fieldColumns+` FROM fields f WHERE f.id = $1 FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Field{}, ErrNotFound
	}
	if err != nil {
		return Field{}, fmt.Errorf("store: lock field: %w", err)
	}
	return f, nil
}

// FieldKeyTaken reports whether a field another field would clash with
// has the key: for a workspace-wide field (projectID nil) any field, for
// a project's field the workspace-wide fields and the project's own.
func (tx *Tx) FieldKeyTaken(ctx context.Context, projectID *string, key string) (bool, error) {
	var taken bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM fields WHERE key = $1
		AND ($2::uuid IS NULL OR project_id IS NULL OR project_id = $2::uuid))`, key, projectID).Scan(&taken)
	if err != nil {
		return false, fmt.Errorf("store: field key taken: %w", err)
	}
	return taken, nil
}

// CountFields returns how many fields a scope has, archived ones
// included.
func (tx *Tx) CountFields(ctx context.Context, projectID *string) (int, error) {
	var n int
	err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM fields WHERE project_id IS NOT DISTINCT FROM $1::uuid`, projectID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: count fields: %w", err)
	}
	return n, nil
}

// InsertField adds a field at the end of its scope and returns it with
// its position.
func (tx *Tx) InsertField(ctx context.Context, f Field, at time.Time) (Field, error) {
	options, err := json.Marshal(f.Options)
	if err != nil {
		return Field{}, err
	}
	err = tx.tx.QueryRow(ctx, `INSERT INTO fields (id, project_id, key, name, type, options, position, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, (SELECT coalesce(max(position), -1) + 1 FROM fields WHERE project_id IS NOT DISTINCT FROM $2::uuid), $7, $7)
		RETURNING position, version`, f.ID, f.ProjectID, f.Key, f.Name, f.Type, options, at).Scan(&f.Position, &f.Version)
	if err != nil {
		return Field{}, fmt.Errorf("store: insert field: %w", err)
	}
	return f, nil
}

// UpdateField stores a field's name, options, position and archived_at,
// and returns its new version.
func (tx *Tx) UpdateField(ctx context.Context, f Field, at time.Time) (int64, error) {
	options, err := json.Marshal(f.Options)
	if err != nil {
		return 0, err
	}
	var version int64
	err = tx.tx.QueryRow(ctx, `UPDATE fields SET name = $2, options = $3, position = $4, archived_at = $5, version = version + 1, updated_at = $6
		WHERE id = $1 RETURNING version`, f.ID, f.Name, options, f.Position, f.ArchivedAt, at).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("store: update field: %w", err)
	}
	return version, nil
}

// FieldOptionUsed reports whether any item's value of a field in the
// workspace namespace uses an option.
func (tx *Tx) FieldOptionUsed(ctx context.Context, key, optionID string) (bool, error) {
	var used bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM custom_field_values
		WHERE namespace = 'workspace' AND key = $1 AND (value = to_jsonb($2::text) OR value @> jsonb_build_array($2::text)))`, key, optionID).Scan(&used)
	if err != nil {
		return false, fmt.Errorf("store: field option used: %w", err)
	}
	return used, nil
}

// FieldForProject returns the field with key that applies to items of a
// project: the workspace-wide one or the project's own, archived or not.
// There is at most one (specs/fields.md).
func (tx *Tx) FieldForProject(ctx context.Context, projectID, key string) (Field, error) {
	f, err := scanField(tx.tx.QueryRow(ctx, `SELECT `+fieldColumns+` FROM fields f
		WHERE f.key = $2 AND (f.project_id IS NULL OR f.project_id = $1)`, projectID, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return Field{}, ErrNotFound
	}
	if err != nil {
		return Field{}, fmt.Errorf("store: field for project: %w", err)
	}
	return f, nil
}

// LockScopeFields locks every field of a scope (projectID nil for the
// workspace-wide fields), archived ones included, and returns them in
// order: by position, then id. Rows are locked in id order so that
// concurrent reorders of one scope can't deadlock.
func (tx *Tx) LockScopeFields(ctx context.Context, projectID *string) ([]Field, error) {
	rows, err := tx.tx.Query(ctx, `SELECT `+fieldColumns+` FROM fields f
		WHERE f.project_id IS NOT DISTINCT FROM $1::uuid ORDER BY f.id FOR UPDATE`, projectID)
	if err != nil {
		return nil, fmt.Errorf("store: lock scope fields: %w", err)
	}
	fields, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Field, error) { return scanField(r) })
	if err != nil {
		return nil, fmt.Errorf("store: lock scope fields: %w", err)
	}
	slices.SortFunc(fields, func(a, b Field) int {
		if c := cmp.Compare(a.Position, b.Position); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return fields, nil
}
