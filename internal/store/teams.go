package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Team is a group of people and agents with the projects they work on
// (specs/teams.md).
type Team struct {
	ID             string
	Key            string
	Name           string
	DescriptionMD  string
	ColorToken     string
	Icon           string   // one emoji; empty for the default icon
	MemberActorIDs []string // sorted
	CreatedAt      time.Time
	UpdatedAt      time.Time
	Version        int64
}

const teamColumns = `t.id::text, t.key, t.name, t.description_md, t.color_token, coalesce(t.icon, ''),
	(SELECT coalesce(array_agg(tm.actor_id::text ORDER BY tm.actor_id), '{}') FROM team_members tm WHERE tm.team_id = t.id),
	t.created_at, t.updated_at, t.version`

func scanTeam(row pgx.Row) (Team, error) {
	var t Team
	err := row.Scan(&t.ID, &t.Key, &t.Name, &t.DescriptionMD, &t.ColorToken, &t.Icon, &t.MemberActorIDs, &t.CreatedAt, &t.UpdatedAt, &t.Version)
	return t, err
}

// team returns a predicate that is true when the viewer can see team t:
// everyone but guests sees every team, and guests see the teams they are
// in.
func (q *visibility) team(t string) string {
	if q.v.ActorID == "" {
		return "false"
	}
	if q.v.Role != "guest" {
		return "true"
	}
	return "EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = " + t + ".id AND tm.actor_id IN " + q.actors() + ")"
}

// GetTeam returns a team the viewer can see, or ErrNotFound.
func (db *DB) GetTeam(ctx context.Context, v Viewer, id string) (Team, error) {
	q := newVisibility(v, id)
	t, err := scanTeam(db.pool.QueryRow(ctx, `SELECT `+teamColumns+` FROM teams t WHERE t.id = $1 AND `+q.team("t"), q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Team{}, ErrNotFound
	}
	if err != nil {
		return Team{}, fmt.Errorf("store: get team: %w", err)
	}
	return t, nil
}

// ListTeams returns up to limit teams the viewer can see, ordered by key,
// starting after afterKey.
func (db *DB) ListTeams(ctx context.Context, v Viewer, afterKey string, limit int) ([]Team, error) {
	q := newVisibility(v, afterKey, limit)
	rows, err := db.pool.Query(ctx, `SELECT `+teamColumns+` FROM teams t
		WHERE t.key > $1 AND `+q.team("t")+` ORDER BY t.key LIMIT $2`, q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list teams: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Team, error) { return scanTeam(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list teams: %w", err)
	}
	return out, nil
}

// InsertTeam adds a team without members.
func (tx *Tx) InsertTeam(ctx context.Context, t Team) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO teams (id, key, name, description_md, color_token, icon, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $7, $6, $6)`, t.ID, t.Key, t.Name, t.DescriptionMD, t.ColorToken, t.CreatedAt, nullIfEmpty(t.Icon))
	if err != nil {
		return fmt.Errorf("store: insert team: %w", err)
	}
	return nil
}

// TeamKeyTaken reports whether a team has key.
func (tx *Tx) TeamKeyTaken(ctx context.Context, key string) (bool, error) {
	var taken bool
	if err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM teams WHERE key = $1)`, key).Scan(&taken); err != nil {
		return false, fmt.Errorf("store: team key taken: %w", err)
	}
	return taken, nil
}

// LockTeam returns a team the viewer can see and locks it until the
// transaction ends, or ErrNotFound.
func (tx *Tx) LockTeam(ctx context.Context, v Viewer, id string) (Team, error) {
	q := newVisibility(v, id)
	t, err := scanTeam(tx.tx.QueryRow(ctx, `SELECT `+teamColumns+` FROM teams t WHERE t.id = $1 AND `+q.team("t")+` FOR UPDATE OF t`, q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Team{}, ErrNotFound
	}
	if err != nil {
		return Team{}, fmt.Errorf("store: lock team: %w", err)
	}
	return t, nil
}

// UpdateTeam replaces a team's name, description, colour and icon, and
// returns its new version.
func (tx *Tx) UpdateTeam(ctx context.Context, t Team, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE teams SET name = $2, description_md = $3, color_token = $4, icon = $6,
		updated_at = $5, version = version + 1 WHERE id = $1 RETURNING version`,
		t.ID, t.Name, t.DescriptionMD, t.ColorToken, at, nullIfEmpty(t.Icon)).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("store: update team: %w", err)
	}
	return version, nil
}

// TeamHasProjects reports whether any project, archived or not, belongs to
// the team.
func (tx *Tx) TeamHasProjects(ctx context.Context, id string) (bool, error) {
	var has bool
	if err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM projects WHERE team_id = $1)`, id).Scan(&has); err != nil {
		return false, fmt.Errorf("store: team has projects: %w", err)
	}
	return has, nil
}

// DeleteTeam deletes a team and its memberships.
func (tx *Tx) DeleteTeam(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM teams WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: delete team: %w", err)
	}
	return nil
}

// AddTeamMemberIfMissing adds a member and reports whether the actor was
// not a member yet.
func (tx *Tx) AddTeamMemberIfMissing(ctx context.Context, teamID, actorID, addedBy string, at time.Time) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `INSERT INTO team_members (team_id, actor_id, added_by, created_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT DO NOTHING`, teamID, actorID, addedBy, at)
	if err != nil {
		return false, fmt.Errorf("store: add team member: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// RemoveTeamMember removes a member and reports whether the actor was one.
func (tx *Tx) RemoveTeamMember(ctx context.Context, teamID, actorID string) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `DELETE FROM team_members WHERE team_id = $1 AND actor_id = $2`, teamID, actorID)
	if err != nil {
		return false, fmt.Errorf("store: remove team member: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// IsTeamMember reports whether the viewer's actor or principal is a member
// of a team.
func (tx *Tx) IsTeamMember(ctx context.Context, v Viewer, teamID string) (bool, error) {
	var ok bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM team_members WHERE team_id = $1 AND actor_id IN ($2, $3))`,
		teamID, v.member(), v.principal()).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("store: is team member: %w", err)
	}
	return ok, nil
}
