package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// InsertRelease adds a release to a project.
func (tx *Tx) InsertRelease(ctx context.Context, r Release, at time.Time) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO releases (id, project_id, name, description_md, starts_on, target_on, released_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)`,
		r.ID, r.ProjectID, r.Name, r.DescriptionMD, r.StartsOn, r.TargetOn, r.ReleasedAt, at)
	if err != nil {
		return fmt.Errorf("store: insert release: %w", err)
	}
	return nil
}

// LockRelease returns a release and locks it until the transaction ends,
// or ErrNotFound.
func (tx *Tx) LockRelease(ctx context.Context, id string) (Release, error) {
	var r Release
	err := tx.tx.QueryRow(ctx, `SELECT `+releaseColumns+` FROM releases WHERE id = $1 FOR UPDATE`, id).Scan(r.scanTargets()...)
	if errors.Is(err, pgx.ErrNoRows) {
		return Release{}, ErrNotFound
	}
	if err != nil {
		return Release{}, fmt.Errorf("store: lock release: %w", err)
	}
	return r, nil
}

// ReleaseNameTaken reports whether another release of the project has
// name, compared case-insensitively.
func (tx *Tx) ReleaseNameTaken(ctx context.Context, projectID, name, exceptID string) (bool, error) {
	var taken bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM releases WHERE project_id = $1 AND lower(name) = lower($2) AND id <> $3)`,
		projectID, name, nullUUID(exceptID)).Scan(&taken)
	if err != nil {
		return false, fmt.Errorf("store: release name taken: %w", err)
	}
	return taken, nil
}

// UpdateRelease replaces a release's name, description, dates and
// released_at, and returns its new version.
func (tx *Tx) UpdateRelease(ctx context.Context, r Release, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE releases SET name = $2, description_md = $3, starts_on = $4, target_on = $5, released_at = $6,
		updated_at = $7, version = version + 1 WHERE id = $1 RETURNING version`,
		r.ID, r.Name, r.DescriptionMD, r.StartsOn, r.TargetOn, r.ReleasedAt, at).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("store: update release: %w", err)
	}
	return version, nil
}

// LockUnfinishedReleaseItems returns the items of a release whose status is
// not in the done or cancelled category, whoever may see them, and locks
// them until the transaction ends.
func (tx *Tx) LockUnfinishedReleaseItems(ctx context.Context, releaseID string) ([]Item, error) {
	rows, err := tx.tx.Query(ctx, `SELECT `+itemColumns+` FROM items i
		WHERE i.release_id = $1 AND EXISTS (SELECT 1 FROM statuses s WHERE s.id = i.status_id AND s.category NOT IN ('done', 'cancelled'))
		ORDER BY i.rank, i.number FOR UPDATE OF i`, releaseID)
	if err != nil {
		return nil, fmt.Errorf("store: unfinished release items: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Item, error) { return scanItem(r) })
	if err != nil {
		return nil, fmt.Errorf("store: unfinished release items: %w", err)
	}
	return out, nil
}

// DeleteRelease clears a release from every item and deletes it. Item
// versions don't change: release.deleted implies the clearing.
func (tx *Tx) DeleteRelease(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE items SET release_id = NULL WHERE release_id = $1`, id); err != nil {
		return fmt.Errorf("store: delete release: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `DELETE FROM releases WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: delete release: %w", err)
	}
	return nil
}
