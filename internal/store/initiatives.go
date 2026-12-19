package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Initiative is a workspace-wide goal that groups projects
// (specs/initiatives.md).
type Initiative struct {
	ID            string
	Name          string
	DescriptionMD string
	Status        string // planned, active or completed
	LeadActorID   *string
	TargetOn      *time.Time
	ProjectIDs    []string // only the projects the viewer can see, sorted
	CreatedAt     time.Time
	UpdatedAt     time.Time
	Version       int64
}

// initiativeColumns selects an initiative as i, with the ids of the
// projects in it that q's viewer can see.
func (q *visibility) initiativeColumns() string {
	return `i.id::text, i.name, i.description_md, i.status, i.lead_actor_id::text, i.target_on,
	(SELECT coalesce(array_agg(ip.project_id::text ORDER BY ip.project_id::text), '{}') FROM initiative_projects ip
		JOIN projects p ON p.id = ip.project_id WHERE ip.initiative_id = i.id AND ` + q.project("p") + `),
	i.created_at, i.updated_at, i.version`
}

func scanInitiative(row pgx.Row) (Initiative, error) {
	var in Initiative
	err := row.Scan(&in.ID, &in.Name, &in.DescriptionMD, &in.Status, &in.LeadActorID, &in.TargetOn, &in.ProjectIDs,
		&in.CreatedAt, &in.UpdatedAt, &in.Version)
	return in, err
}

// ListInitiatives returns every initiative, by name and then id, with the
// projects the viewer can see. Guests see none (specs/initiatives.md).
func (db *DB) ListInitiatives(ctx context.Context, v Viewer) ([]Initiative, error) {
	if v.Role == "guest" || v.ActorID == "" {
		return []Initiative{}, nil
	}
	q := newVisibility(v)
	rows, err := db.pool.Query(ctx, `SELECT `+q.initiativeColumns()+` FROM initiatives i ORDER BY lower(i.name), i.id`, q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list initiatives: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Initiative, error) { return scanInitiative(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list initiatives: %w", err)
	}
	return out, nil
}

// LockInitiative returns an initiative, with the projects the viewer can
// see, and locks it until the transaction ends. It returns ErrNotFound
// when there is none or the viewer is a guest.
func (tx *Tx) LockInitiative(ctx context.Context, v Viewer, id string) (Initiative, error) {
	if v.Role == "guest" || v.ActorID == "" {
		return Initiative{}, ErrNotFound
	}
	q := newVisibility(v)
	in, err := scanInitiative(tx.tx.QueryRow(ctx, `SELECT `+q.initiativeColumns()+` FROM initiatives i WHERE i.id = `+q.arg(id)+` FOR UPDATE OF i`, q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Initiative{}, ErrNotFound
	}
	if err != nil {
		return Initiative{}, fmt.Errorf("store: lock initiative: %w", err)
	}
	return in, nil
}

// InsertInitiative stores a new initiative without projects.
func (tx *Tx) InsertInitiative(ctx context.Context, in Initiative) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO initiatives (id, name, description_md, status, lead_actor_id, target_on, created_at, updated_at, version)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, in.ID, in.Name, in.DescriptionMD, in.Status, in.LeadActorID, in.TargetOn,
		in.CreatedAt, in.UpdatedAt, max(in.Version, 1))
	if err != nil {
		return fmt.Errorf("store: insert initiative: %w", err)
	}
	return nil
}

// UpdateInitiative stores an initiative's name, description, status, lead
// and target day, and returns its new version.
func (tx *Tx) UpdateInitiative(ctx context.Context, in Initiative, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE initiatives SET name = $2, description_md = $3, status = $4, lead_actor_id = $5, target_on = $6,
		updated_at = $7, version = version + 1 WHERE id = $1 RETURNING version`,
		in.ID, in.Name, in.DescriptionMD, in.Status, in.LeadActorID, in.TargetOn, at).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("store: update initiative: %w", err)
	}
	return version, nil
}

// DeleteInitiative deletes an initiative. Its projects are not changed.
func (tx *Tx) DeleteInitiative(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM initiatives WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: delete initiative: %w", err)
	}
	return nil
}

// InitiativeNameTaken reports whether another initiative has the name,
// compared case-insensitively.
func (tx *Tx) InitiativeNameTaken(ctx context.Context, name, exceptID string) (bool, error) {
	var taken bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM initiatives WHERE lower(name) = lower($1) AND id <> $2::uuid)`,
		name, nullUUID(exceptID)).Scan(&taken)
	if err != nil {
		return false, fmt.Errorf("store: initiative name taken: %w", err)
	}
	return taken, nil
}

// CountInitiatives returns how many initiatives the workspace has.
func (tx *Tx) CountInitiatives(ctx context.Context) (int, error) {
	var n int
	if err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM initiatives`).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count initiatives: %w", err)
	}
	return n, nil
}

// AddInitiativeProject puts a project in an initiative and reports
// whether it was not in it yet.
func (tx *Tx) AddInitiativeProject(ctx context.Context, initiativeID, projectID string, at time.Time) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `INSERT INTO initiative_projects (initiative_id, project_id, created_at) VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING`, initiativeID, projectID, at)
	if err != nil {
		return false, fmt.Errorf("store: add initiative project: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// RemoveInitiativeProject takes a project out of an initiative and
// reports whether it was in it.
func (tx *Tx) RemoveInitiativeProject(ctx context.Context, initiativeID, projectID string) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `DELETE FROM initiative_projects WHERE initiative_id = $1 AND project_id = $2`, initiativeID, projectID)
	if err != nil {
		return false, fmt.Errorf("store: remove initiative project: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
