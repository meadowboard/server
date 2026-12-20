package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ProjectUpdate is a post on how a project is going.
type ProjectUpdate struct {
	ID           string
	ProjectID    string
	AuthorID     string
	OnBehalfOfID string
	Health       string // on_track, at_risk or off_track
	BodyMD       string
	CreatedAt    time.Time
	Version      int64
}

const projectUpdateColumns = `u.id::text, u.project_id::text, u.author_actor_id::text, u.on_behalf_of_actor_id::text,
	u.health, u.body_md, u.created_at, u.version`

func scanProjectUpdate(row pgx.Row) (ProjectUpdate, error) {
	var u ProjectUpdate
	err := row.Scan(&u.ID, &u.ProjectID, &u.AuthorID, &u.OnBehalfOfID, &u.Health, &u.BodyMD, &u.CreatedAt, &u.Version)
	return u, err
}

// InsertProjectUpdate stores a new project update.
func (tx *Tx) InsertProjectUpdate(ctx context.Context, u ProjectUpdate) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO project_updates (id, project_id, author_actor_id, on_behalf_of_actor_id, health, body_md, created_at, updated_at, version)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7, $8)`, u.ID, u.ProjectID, u.AuthorID, u.OnBehalfOfID, u.Health, u.BodyMD, u.CreatedAt, max(u.Version, 1))
	if err != nil {
		return fmt.Errorf("store: insert project update: %w", err)
	}
	return nil
}

// LockProjectUpdate returns an update of a project the viewer can see and
// locks it until the transaction ends, or ErrNotFound.
func (tx *Tx) LockProjectUpdate(ctx context.Context, v Viewer, id string) (ProjectUpdate, error) {
	q := newVisibility(v, id)
	u, err := scanProjectUpdate(tx.tx.QueryRow(ctx, `SELECT `+projectUpdateColumns+` FROM project_updates u
		JOIN projects p ON p.id = u.project_id WHERE u.id = $1 AND `+q.project("p")+` FOR UPDATE OF u`, q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return ProjectUpdate{}, ErrNotFound
	}
	if err != nil {
		return ProjectUpdate{}, fmt.Errorf("store: lock project update: %w", err)
	}
	return u, nil
}

// DeleteProjectUpdate deletes a project update.
func (tx *Tx) DeleteProjectUpdate(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM project_updates WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: delete project update: %w", err)
	}
	return nil
}

// ProjectUpdateCursor is the position after which a page of project
// updates starts.
type ProjectUpdateCursor struct {
	CreatedAt time.Time
	ID        string
}

// ListProjectUpdates returns the updates of a project the viewer can see,
// newest first. It returns ErrNotFound when the project is not visible.
func (db *DB) ListProjectUpdates(ctx context.Context, v Viewer, projectID string, after *ProjectUpdateCursor, limit int) ([]ProjectUpdate, error) {
	q := newVisibility(v, projectID)
	var visible bool
	if err := db.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM projects p WHERE p.id = $1 AND `+q.project("p")+`)`, q.args...).Scan(&visible); err != nil {
		return nil, fmt.Errorf("store: list project updates: %w", err)
	}
	if !visible {
		return nil, ErrNotFound
	}
	q = newVisibility(v, projectID)
	where := "u.project_id = $1"
	if after != nil {
		where += " AND (u.created_at, u.id) < (" + q.arg(after.CreatedAt) + ", " + q.arg(after.ID) + "::uuid)"
	}
	rows, err := db.pool.Query(ctx, `SELECT `+projectUpdateColumns+` FROM project_updates u WHERE `+where+`
		ORDER BY u.created_at DESC, u.id DESC LIMIT `+q.arg(limit), q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list project updates: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ProjectUpdate, error) { return scanProjectUpdate(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list project updates: %w", err)
	}
	return out, nil
}

// LatestProjectUpdates returns the newest update of each of the given
// projects that has one. The caller has already checked that it may see
// the projects.
func (db *DB) LatestProjectUpdates(ctx context.Context, projectIDs []string) ([]ProjectUpdate, error) {
	if len(projectIDs) == 0 {
		return []ProjectUpdate{}, nil
	}
	rows, err := db.pool.Query(ctx, `SELECT `+projectUpdateColumns+` FROM (
			SELECT p.*, row_number() OVER (PARTITION BY p.project_id ORDER BY p.created_at DESC, p.id DESC) AS rn
			FROM project_updates p WHERE p.project_id = ANY($1::uuid[])
		) u WHERE u.rn = 1 ORDER BY u.project_id`, projectIDs)
	if err != nil {
		return nil, fmt.Errorf("store: latest project updates: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ProjectUpdate, error) { return scanProjectUpdate(r) })
	if err != nil {
		return nil, fmt.Errorf("store: latest project updates: %w", err)
	}
	return out, nil
}
