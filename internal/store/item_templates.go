package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ItemTemplate is a project's starting point for new items
// (specs/item-templates.md).
type ItemTemplate struct {
	ID        string
	ProjectID string
	Name      string
	Title     string
	BodyMD    string
	Priority  int
	Estimate  *int
	// StatusID is the status new items start in; nil for the project's
	// default.
	StatusID *string
	// AssigneeActorID is who new items are assigned to; nil for nobody.
	AssigneeActorID *string
	LabelIDs        []string // sorted
	CreatedAt       time.Time
	UpdatedAt       time.Time
	Version         int64
}

const itemTemplateColumns = `t.id::text, t.project_id::text, t.name, t.title, t.body_md, t.priority, t.estimate, t.status_id::text, t.assignee_actor_id::text,
	(SELECT coalesce(array_agg(tl.label_id::text ORDER BY tl.label_id::text), '{}') FROM item_template_labels tl WHERE tl.template_id = t.id),
	t.created_at, t.updated_at, t.version`

func scanItemTemplate(row pgx.Row) (ItemTemplate, error) {
	var t ItemTemplate
	err := row.Scan(&t.ID, &t.ProjectID, &t.Name, &t.Title, &t.BodyMD, &t.Priority, &t.Estimate, &t.StatusID, &t.AssigneeActorID, &t.LabelIDs, &t.CreatedAt, &t.UpdatedAt, &t.Version)
	return t, err
}

// InsertItemTemplate stores a new item template with its labels.
func (tx *Tx) InsertItemTemplate(ctx context.Context, t ItemTemplate) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO item_templates (id, project_id, name, title, body_md, priority, estimate, status_id, assignee_actor_id, created_at, updated_at, version)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $11, $12, $8, $9, $10)`, t.ID, t.ProjectID, t.Name, t.Title, t.BodyMD, t.Priority, t.Estimate,
		t.CreatedAt, t.UpdatedAt, max(t.Version, 1), t.StatusID, t.AssigneeActorID)
	if err != nil {
		return fmt.Errorf("store: insert item template: %w", err)
	}
	return tx.setItemTemplateLabels(ctx, t.ID, t.LabelIDs)
}

func (tx *Tx) setItemTemplateLabels(ctx context.Context, id string, labels []string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM item_template_labels WHERE template_id = $1`, id); err != nil {
		return fmt.Errorf("store: item template labels: %w", err)
	}
	for _, l := range labels {
		if _, err := tx.tx.Exec(ctx, `INSERT INTO item_template_labels (template_id, label_id) VALUES ($1, $2)`, id, l); err != nil {
			return fmt.Errorf("store: item template labels: %w", err)
		}
	}
	return nil
}

// UpdateItemTemplate stores a template's name, title, body, priority,
// estimate, status, assignee and labels, and returns its new version.
func (tx *Tx) UpdateItemTemplate(ctx context.Context, t ItemTemplate, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE item_templates SET name = $2, title = $3, body_md = $4, priority = $5, estimate = $6, status_id = $8,
		assignee_actor_id = $9, updated_at = $7, version = version + 1 WHERE id = $1 RETURNING version`,
		t.ID, t.Name, t.Title, t.BodyMD, t.Priority, t.Estimate, at, t.StatusID, t.AssigneeActorID).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("store: update item template: %w", err)
	}
	return version, tx.setItemTemplateLabels(ctx, t.ID, t.LabelIDs)
}

// LockItemTemplate returns a template of a project the viewer can see and
// locks it until the transaction ends, or ErrNotFound.
func (tx *Tx) LockItemTemplate(ctx context.Context, v Viewer, id string) (ItemTemplate, error) {
	q := newVisibility(v, id)
	t, err := scanItemTemplate(tx.tx.QueryRow(ctx, `SELECT `+itemTemplateColumns+` FROM item_templates t
		JOIN projects p ON p.id = t.project_id WHERE t.id = $1 AND `+q.project("p")+` FOR UPDATE OF t`, q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return ItemTemplate{}, ErrNotFound
	}
	if err != nil {
		return ItemTemplate{}, fmt.Errorf("store: lock item template: %w", err)
	}
	return t, nil
}

// DeleteItemTemplate deletes an item template.
func (tx *Tx) DeleteItemTemplate(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM item_templates WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: delete item template: %w", err)
	}
	return nil
}

// ItemTemplateNameTaken reports whether another template of the project
// has the name, compared case-insensitively.
func (tx *Tx) ItemTemplateNameTaken(ctx context.Context, projectID, name, exceptID string) (bool, error) {
	var taken bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM item_templates WHERE project_id = $1 AND lower(name) = lower($2) AND id <> $3::uuid)`,
		projectID, name, nullUUID(exceptID)).Scan(&taken)
	if err != nil {
		return false, fmt.Errorf("store: item template name taken: %w", err)
	}
	return taken, nil
}

// CountItemTemplates returns how many templates a project has.
func (tx *Tx) CountItemTemplates(ctx context.Context, projectID string) (int, error) {
	var n int
	if err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM item_templates WHERE project_id = $1`, projectID).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count item templates: %w", err)
	}
	return n, nil
}

// ListItemTemplates returns the templates of a project the viewer can
// see, by name and then id. It returns ErrNotFound when the project is
// not visible.
func (db *DB) ListItemTemplates(ctx context.Context, v Viewer, projectID string) ([]ItemTemplate, error) {
	q := newVisibility(v, projectID)
	var visible bool
	if err := db.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM projects p WHERE p.id = $1 AND `+q.project("p")+`)`, q.args...).Scan(&visible); err != nil {
		return nil, fmt.Errorf("store: list item templates: %w", err)
	}
	if !visible {
		return nil, ErrNotFound
	}
	rows, err := db.pool.Query(ctx, `SELECT `+itemTemplateColumns+` FROM item_templates t WHERE t.project_id = $1
		ORDER BY lower(t.name), t.id`, projectID)
	if err != nil {
		return nil, fmt.Errorf("store: list item templates: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ItemTemplate, error) { return scanItemTemplate(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list item templates: %w", err)
	}
	return out, nil
}
