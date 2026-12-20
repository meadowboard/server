package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// View is a saved view (specs/views.md).
type View struct {
	ID           string
	Name         string
	Description  string // empty when not described
	ScopeKind    string // workspace, team or project
	ScopeID      string // the team or project; empty for the workspace
	OwnerActorID string
	Shared       bool
	Layout       string
	Filter       json.RawMessage
	GroupBy      string // empty for no grouping
	SubGroupBy   string // empty for none
	OrderField   string
	OrderDesc    bool
	Properties   []string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	Version      int64
}

const viewColumns = `w.id::text, w.name, w.description, w.scope_kind, coalesce(w.team_id::text, w.project_id::text, ''), w.owner_actor_id::text, w.shared,
	w.layout, w.filter, coalesce(w.group_by, ''), coalesce(w.sub_group_by, ''), w.order_field, w.order_desc, w.properties,
	w.created_at, w.updated_at, w.version`

func scanView(row pgx.Row) (View, error) {
	var w View
	err := row.Scan(&w.ID, &w.Name, &w.Description, &w.ScopeKind, &w.ScopeID, &w.OwnerActorID, &w.Shared, &w.Layout, &w.Filter, &w.GroupBy, &w.SubGroupBy,
		&w.OrderField, &w.OrderDesc, &w.Properties, &w.CreatedAt, &w.UpdatedAt, &w.Version)
	if err == nil {
		// jsonb adds spaces; clients and change detection get the compact form.
		var compact bytes.Buffer
		if json.Compact(&compact, w.Filter) == nil {
			w.Filter = compact.Bytes()
		}
	}
	return w, err
}

// view returns a predicate that is true when the viewer can see view w:
// its own personal views, and shared views whose scope it can see.
func (q *visibility) view(w string) string {
	if q.v.ActorID == "" {
		return "false"
	}
	scope := `(CASE ` + w + `.scope_kind
		WHEN 'project' THEN EXISTS (SELECT 1 FROM projects p WHERE p.id = ` + w + `.project_id AND ` + q.project("p") + `)
		WHEN 'team' THEN EXISTS (SELECT 1 FROM teams t WHERE t.id = ` + w + `.team_id AND ` + q.team("t") + `)
		ELSE true END)`
	return "((" + w + ".shared AND " + scope + ") OR (NOT " + w + ".shared AND " + w + ".owner_actor_id = " + q.arg(q.v.principal()) + "::uuid))"
}

// ViewFilter narrows ListViews. An empty ScopeKind lists every scope.
type ViewFilter struct {
	ScopeKind string
	ScopeID   string
}

// ListViews returns up to limit views the viewer can see, in id order
// (oldest first), after afterID.
func (db *DB) ListViews(ctx context.Context, v Viewer, f ViewFilter, afterID string, limit int) ([]View, error) {
	q := newVisibility(v, nullUUID(afterID), limit)
	where := "($1::uuid IS NULL OR w.id > $1) AND " + q.view("w")
	switch f.ScopeKind {
	case "workspace":
		where += " AND w.scope_kind = 'workspace'"
	case "team":
		where += " AND w.team_id = " + q.arg(f.ScopeID) + "::uuid"
	case "project":
		where += " AND w.project_id = " + q.arg(f.ScopeID) + "::uuid"
	}
	rows, err := db.pool.Query(ctx, `SELECT `+viewColumns+` FROM views w WHERE `+where+` ORDER BY w.id LIMIT $2`, q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list views: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (View, error) { return scanView(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list views: %w", err)
	}
	return out, nil
}

// GetView returns a view the viewer can see, or ErrNotFound.
func (db *DB) GetView(ctx context.Context, v Viewer, id string) (View, error) {
	q := newVisibility(v, id)
	w, err := scanView(db.pool.QueryRow(ctx, `SELECT `+viewColumns+` FROM views w WHERE w.id = $1 AND `+q.view("w"), q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return View{}, ErrNotFound
	}
	if err != nil {
		return View{}, fmt.Errorf("store: get view: %w", err)
	}
	return w, nil
}

// LockView returns a view the viewer can see and locks it until the
// transaction ends, or ErrNotFound.
func (tx *Tx) LockView(ctx context.Context, v Viewer, id string) (View, error) {
	q := newVisibility(v, id)
	w, err := scanView(tx.tx.QueryRow(ctx, `SELECT `+viewColumns+` FROM views w WHERE w.id = $1 AND `+q.view("w")+` FOR UPDATE OF w`, q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return View{}, ErrNotFound
	}
	if err != nil {
		return View{}, fmt.Errorf("store: lock view: %w", err)
	}
	return w, nil
}

func (w View) scopeColumns() (team, project any) {
	switch w.ScopeKind {
	case "team":
		return w.ScopeID, nil
	case "project":
		return nil, w.ScopeID
	}
	return nil, nil
}

// InsertView adds a view.
func (tx *Tx) InsertView(ctx context.Context, w View) error {
	team, project := w.scopeColumns()
	_, err := tx.tx.Exec(ctx, `INSERT INTO views (id, name, description, scope_kind, team_id, project_id, owner_actor_id, shared, layout, filter,
			group_by, sub_group_by, order_field, order_desc, properties, created_at, updated_at)
		VALUES ($1, $2, $16, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $15)`,
		w.ID, w.Name, w.ScopeKind, team, project, w.OwnerActorID, w.Shared, w.Layout, w.Filter,
		nullIfEmpty(w.GroupBy), nullIfEmpty(w.SubGroupBy), w.OrderField, w.OrderDesc, w.Properties, w.CreatedAt, w.Description)
	if err != nil {
		return fmt.Errorf("store: insert view: %w", err)
	}
	return nil
}

// UpdateView replaces a view's settings (not its scope or owner) and
// returns its new version.
func (tx *Tx) UpdateView(ctx context.Context, w View, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE views SET name = $2, shared = $3, layout = $4, filter = $5, group_by = $6, sub_group_by = $7,
		order_field = $8, order_desc = $9, properties = $10, description = $12, updated_at = $11, version = version + 1 WHERE id = $1 RETURNING version`,
		w.ID, w.Name, w.Shared, w.Layout, w.Filter, nullIfEmpty(w.GroupBy), nullIfEmpty(w.SubGroupBy), w.OrderField, w.OrderDesc, w.Properties, at, w.Description).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("store: update view: %w", err)
	}
	return version, nil
}

// DeleteView deletes a view.
func (tx *Tx) DeleteView(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM views WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: delete view: %w", err)
	}
	return nil
}

// TeamViews returns every view scoped to a team, whoever owns it.
func (tx *Tx) TeamViews(ctx context.Context, teamID string) ([]View, error) {
	rows, err := tx.tx.Query(ctx, `SELECT `+viewColumns+` FROM views w WHERE w.team_id = $1 ORDER BY w.id FOR UPDATE OF w`, teamID)
	if err != nil {
		return nil, fmt.Errorf("store: team views: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (View, error) { return scanView(r) })
	if err != nil {
		return nil, fmt.Errorf("store: team views: %w", err)
	}
	return out, nil
}
