package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// UpdateProject replaces a project's name, visibility, description, lead,
// features, team, icon, dates, state, estimate scale and method, and bumps
// its version.
func (tx *Tx) UpdateProject(ctx context.Context, p Project, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE projects SET name = $2, visibility = $3, description_md = $4, lead_actor_id = $5, features = $6,
		team_id = $8, icon = $9, starts_on = $10, target_on = $11, state = $12, estimate_scale = $13, method = $14, updated_at = $7, version = version + 1 WHERE id = $1 RETURNING version`,
		p.ID, p.Name, p.Visibility, p.DescriptionMD, nullIfEmpty(p.LeadActorID), p.Features, at, nullIfEmpty(p.TeamID), nullIfEmpty(p.Icon), p.StartsOn, p.TargetOn, projectState(p.State), estimateScale(p.EstimateScale), projectMethod(p.Method, p.Features)).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("store: update project: %w", err)
	}
	return version, nil
}

// IsProjectMember reports whether the viewer's actor or principal is a
// member of a project, directly or through the project's team.
func (tx *Tx) IsProjectMember(ctx context.Context, v Viewer, projectID string) (bool, error) {
	var ok bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM project_members WHERE project_id = $1 AND actor_id IN ($2, $3))
		OR EXISTS (SELECT 1 FROM projects p JOIN team_members tm ON tm.team_id = p.team_id WHERE p.id = $1 AND tm.actor_id IN ($2, $3))`,
		projectID, v.member(), v.principal()).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("store: is project member: %w", err)
	}
	return ok, nil
}

// AddProjectMemberIfMissing adds a member and reports whether the actor
// was not a member yet.
func (tx *Tx) AddProjectMemberIfMissing(ctx context.Context, projectID, actorID, addedBy string, at time.Time) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `INSERT INTO project_members (project_id, actor_id, added_by, created_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT DO NOTHING`, projectID, actorID, addedBy, at)
	if err != nil {
		return false, fmt.Errorf("store: add project member: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// RemoveProjectMember removes a member and reports whether it was one.
func (tx *Tx) RemoveProjectMember(ctx context.Context, projectID, actorID string) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `DELETE FROM project_members WHERE project_id = $1 AND actor_id = $2`, projectID, actorID)
	if err != nil {
		return false, fmt.Errorf("store: remove project member: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ProjectMemberCount returns how many members a project has.
func (tx *Tx) ProjectMemberCount(ctx context.Context, projectID string) (int, error) {
	var n int
	if err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM project_members WHERE project_id = $1`, projectID).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count project members: %w", err)
	}
	return n, nil
}

// projectFollowers is the SQL set of actors who follow project $1: its
// lead and members and whoever chose to follow it, except those who
// chose not to (specs/notifications.md, Following projects).
const projectFollowers = `(SELECT lead_actor_id AS actor_id FROM projects WHERE id = $1 AND lead_actor_id IS NOT NULL
	UNION SELECT actor_id FROM project_members WHERE project_id = $1
	UNION SELECT actor_id FROM project_follows WHERE project_id = $1 AND following
	EXCEPT SELECT actor_id FROM project_follows WHERE project_id = $1 AND NOT following)`

// ProjectFollowers returns the actors told about a project's updates.
func (tx *Tx) ProjectFollowers(ctx context.Context, projectID string) ([]string, error) {
	rows, err := tx.tx.Query(ctx, `SELECT actor_id::text FROM `+projectFollowers+` f ORDER BY 1`, projectID)
	if err != nil {
		return nil, fmt.Errorf("store: read project followers: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: read project followers: %w", err)
	}
	return ids, nil
}

// IsFollowingProject reports whether the actor follows the project.
func (db *DB) IsFollowingProject(ctx context.Context, projectID, actorID string) (bool, error) {
	var following bool
	err := db.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+projectFollowers+` f WHERE f.actor_id = $2)`, projectID, actorID).Scan(&following)
	if err != nil {
		return false, fmt.Errorf("store: read project follow: %w", err)
	}
	return following, nil
}

// SetProjectFollow records a person's explicit choice to follow a project
// or not, and reports whether it changed: making the same explicit
// choice again changes nothing.
func (tx *Tx) SetProjectFollow(ctx context.Context, projectID, actorID string, following bool, at time.Time) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `INSERT INTO project_follows (project_id, actor_id, following, created_at, updated_at) VALUES ($1, $2, $3, $4, $4)
		ON CONFLICT (project_id, actor_id) DO UPDATE SET following = excluded.following, updated_at = excluded.updated_at
		WHERE project_follows.following <> excluded.following`, projectID, actorID, following, at)
	if err != nil {
		return false, fmt.Errorf("store: set project follow: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ProjectOfUpdate returns the id and name of the project a project
// update was posted to, or ErrNotFound once it is deleted.
func (db *DB) ProjectOfUpdate(ctx context.Context, updateID string) (id, name string, err error) {
	err = db.pool.QueryRow(ctx, `SELECT p.id::text, p.name FROM project_updates u JOIN projects p ON p.id = u.project_id WHERE u.id = $1`,
		updateID).Scan(&id, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("store: read project of update: %w", err)
	}
	return id, name, nil
}

// ProjectEstimateScale returns the estimate scale of a project.
func (tx *Tx) ProjectEstimateScale(ctx context.Context, projectID string) (string, error) {
	var scale string
	if err := tx.tx.QueryRow(ctx, `SELECT estimate_scale FROM projects WHERE id = $1`, projectID).Scan(&scale); err != nil {
		return "", fmt.Errorf("store: project estimate scale: %w", err)
	}
	return scale, nil
}
