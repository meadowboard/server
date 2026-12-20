package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ProjectLink is a web page a project points to.
type ProjectLink struct {
	ID          string
	ProjectID   string
	URL         string
	Title       string
	CreatedByID string
	CreatedAt   time.Time
}

const projectLinkColumns = `l.id::text, l.project_id::text, l.url, l.title, l.created_by_actor_id::text, l.created_at`

func scanProjectLink(row pgx.Row) (ProjectLink, error) {
	var l ProjectLink
	err := row.Scan(&l.ID, &l.ProjectID, &l.URL, &l.Title, &l.CreatedByID, &l.CreatedAt)
	return l, err
}

// InsertProjectLink stores a new project link.
func (tx *Tx) InsertProjectLink(ctx context.Context, l ProjectLink) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO project_links (id, project_id, url, title, created_by_actor_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)`, l.ID, l.ProjectID, l.URL, l.Title, l.CreatedByID, l.CreatedAt)
	if err != nil {
		return fmt.Errorf("store: insert project link: %w", err)
	}
	return nil
}

// CountProjectLinks returns how many links a project has.
func (tx *Tx) CountProjectLinks(ctx context.Context, projectID string) (int, error) {
	var n int
	if err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM project_links WHERE project_id = $1`, projectID).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count project links: %w", err)
	}
	return n, nil
}

// LockProjectLink returns a link of a project the viewer can see and locks
// it until the transaction ends, or ErrNotFound.
func (tx *Tx) LockProjectLink(ctx context.Context, v Viewer, id string) (ProjectLink, error) {
	q := newVisibility(v, id)
	l, err := scanProjectLink(tx.tx.QueryRow(ctx, `SELECT `+projectLinkColumns+` FROM project_links l
		JOIN projects p ON p.id = l.project_id WHERE l.id = $1 AND `+q.project("p")+` FOR UPDATE OF l`, q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return ProjectLink{}, ErrNotFound
	}
	if err != nil {
		return ProjectLink{}, fmt.Errorf("store: lock project link: %w", err)
	}
	return l, nil
}

// DeleteProjectLink deletes a project link.
func (tx *Tx) DeleteProjectLink(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM project_links WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: delete project link: %w", err)
	}
	return nil
}

// ListProjectLinks returns the links of a project the viewer can see,
// oldest first. It returns ErrNotFound when the project is not visible.
func (db *DB) ListProjectLinks(ctx context.Context, v Viewer, projectID string) ([]ProjectLink, error) {
	q := newVisibility(v, projectID)
	var visible bool
	if err := db.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM projects p WHERE p.id = $1 AND `+q.project("p")+`)`, q.args...).Scan(&visible); err != nil {
		return nil, fmt.Errorf("store: list project links: %w", err)
	}
	if !visible {
		return nil, ErrNotFound
	}
	rows, err := db.pool.Query(ctx, `SELECT `+projectLinkColumns+` FROM project_links l WHERE l.project_id = $1 ORDER BY l.created_at, l.id`, projectID)
	if err != nil {
		return nil, fmt.Errorf("store: list project links: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ProjectLink, error) { return scanProjectLink(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list project links: %w", err)
	}
	return out, nil
}
