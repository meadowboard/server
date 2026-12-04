package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Favorite is a target pinned to a person's sidebar (specs/favorites.md).
type Favorite struct {
	Kind string // project, team, view, cycle or release
	ID   string
}

// favoriteVisible returns a predicate that is true when the viewer can
// see favourite f's target.
func (q *visibility) favoriteVisible(f string) string {
	return `(CASE ` + f + `.kind
		WHEN 'project' THEN EXISTS (SELECT 1 FROM projects p WHERE p.id = ` + f + `.target_id AND ` + q.project("p") + `)
		WHEN 'team' THEN EXISTS (SELECT 1 FROM teams t WHERE t.id = ` + f + `.target_id AND ` + q.team("t") + `)
		WHEN 'view' THEN EXISTS (SELECT 1 FROM views w WHERE w.id = ` + f + `.target_id AND ` + q.view("w") + `)
		WHEN 'cycle' THEN EXISTS (SELECT 1 FROM cycles c JOIN projects p ON p.id = c.project_id WHERE c.id = ` + f + `.target_id AND ` + q.project("p") + `)
		WHEN 'release' THEN EXISTS (SELECT 1 FROM releases r JOIN projects p ON p.id = r.project_id WHERE r.id = ` + f + `.target_id AND ` + q.project("p") + `)
		ELSE false END)`
}

// ListFavorites returns the viewer's favourites whose targets it can see,
// in order.
func (db *DB) ListFavorites(ctx context.Context, v Viewer) ([]Favorite, error) {
	q := newVisibility(v, v.ActorID)
	rows, err := db.pool.Query(ctx, `SELECT f.kind, f.target_id::text FROM favorites f
		WHERE f.actor_id = $1 AND `+q.favoriteVisible("f")+` ORDER BY f.position`, q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list favorites: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Favorite, error) {
		var f Favorite
		return f, r.Scan(&f.Kind, &f.ID)
	})
	if err != nil {
		return nil, fmt.Errorf("store: list favorites: %w", err)
	}
	return out, nil
}

// FavoriteVisible reports whether the viewer can see a favourite's target.
func (tx *Tx) FavoriteVisible(ctx context.Context, v Viewer, f Favorite) (bool, error) {
	q := newVisibility(v, f.Kind, f.ID)
	var ok bool
	if err := tx.tx.QueryRow(ctx, `SELECT `+q.favoriteVisible("f")+` FROM (SELECT $1::text AS kind, $2::uuid AS target_id) f`, q.args...).Scan(&ok); err != nil {
		return false, fmt.Errorf("store: favorite visible: %w", err)
	}
	return ok, nil
}

// ReplaceFavorites replaces a person's favourites and reports whether the
// stored list changed. Stored entries whose targets are gone count as
// part of the old list.
func (tx *Tx) ReplaceFavorites(ctx context.Context, actorID string, list []Favorite, at time.Time) (bool, error) {
	rows, err := tx.tx.Query(ctx, `SELECT kind, target_id::text FROM favorites WHERE actor_id = $1 ORDER BY position FOR UPDATE`, actorID)
	if err != nil {
		return false, fmt.Errorf("store: replace favorites: %w", err)
	}
	old, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Favorite, error) {
		var f Favorite
		return f, r.Scan(&f.Kind, &f.ID)
	})
	if err != nil {
		return false, fmt.Errorf("store: replace favorites: %w", err)
	}
	if len(old) == len(list) {
		same := true
		for i := range old {
			same = same && old[i] == list[i]
		}
		if same {
			return false, nil
		}
	}
	if _, err := tx.tx.Exec(ctx, `DELETE FROM favorites WHERE actor_id = $1`, actorID); err != nil {
		return false, fmt.Errorf("store: replace favorites: %w", err)
	}
	for i, f := range list {
		if _, err := tx.tx.Exec(ctx, `INSERT INTO favorites (actor_id, position, kind, target_id, created_at) VALUES ($1, $2, $3, $4, $5)`,
			actorID, i, f.Kind, f.ID, at); err != nil {
			return false, fmt.Errorf("store: replace favorites: %w", err)
		}
	}
	return true, nil
}
