package store

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
)

// Snapshot is everything a viewer may see in some projects at Seq
// (specs/mutations-and-sync.md, bootstrap).
type Snapshot struct {
	Seq         int64
	Projects    []Project
	Statuses    []Status
	Labels      []Label
	Cycles      []Cycle
	Releases    []Release
	Fields      []Field
	Teams       []Team
	Views       []View
	Favorites   []Favorite
	Preferences Preferences
	Items       []Item
	ItemLinks   []ItemLink
	Comments    []Comment
	Attachments []Attachment
	Actors      []Actor
}

// SnapshotOptions says what a snapshot includes besides projects and their
// workflows.
type SnapshotOptions struct {
	Items    bool // items, links and attachments
	Comments bool // comments of the items
}

// TakeSnapshot reads a consistent snapshot of the projects the viewer can
// see among projectIDs, at the event log's head. Projects the viewer can't
// see are left out without an error, so the answer doesn't tell whether
// they exist. Links are included when both items are in the snapshot.
func (db *DB) TakeSnapshot(ctx context.Context, v Viewer, projectIDs []string, opts SnapshotOptions) (Snapshot, error) {
	tx, err := db.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Snapshot{}, fmt.Errorf("store: snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	return takeSnapshot(ctx, tx, v, projectIDs, opts)
}

// takeSnapshot is TakeSnapshot in a repeatable read transaction.
func takeSnapshot(ctx context.Context, tx pgx.Tx, v Viewer, projectIDs []string, opts SnapshotOptions) (Snapshot, error) {
	var err error
	var s Snapshot
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(seq), 0) FROM events`).Scan(&s.Seq); err != nil {
		return Snapshot{}, fmt.Errorf("store: snapshot head: %w", err)
	}
	q := newVisibility(v, projectIDs)
	s.Projects, err = collect(ctx, tx, scanProject, `SELECT `+projectColumns+` FROM projects p
		WHERE p.id = ANY($1::uuid[]) AND `+q.project("p")+` ORDER BY p.key`, q.args...)
	if err != nil {
		return Snapshot{}, fmt.Errorf("store: snapshot projects: %w", err)
	}
	ids := make([]string, len(s.Projects))
	for i, p := range s.Projects {
		ids[i] = p.ID
	}
	if s.Statuses, err = collect(ctx, tx, func(r pgx.Row) (Status, error) {
		var st Status
		return st, r.Scan(&st.ID, &st.ProjectID, &st.NameKey, &st.Name, &st.Category, &st.Position, &st.Version)
	}, `SELECT id::text, project_id::text, name_key, name, category, position, version
		FROM statuses WHERE project_id = ANY($1::uuid[]) ORDER BY project_id, position, id`, ids); err != nil {
		return Snapshot{}, fmt.Errorf("store: snapshot statuses: %w", err)
	}
	if s.Labels, err = collect(ctx, tx, func(r pgx.Row) (Label, error) {
		var l Label
		return l, r.Scan(&l.ID, &l.ProjectID, &l.Name, &l.ColorToken, &l.Description, &l.Version)
	}, `SELECT id::text, project_id::text, name, color_token, description, version
		FROM labels WHERE project_id = ANY($1::uuid[]) ORDER BY project_id, lower(name), id`, ids); err != nil {
		return Snapshot{}, fmt.Errorf("store: snapshot labels: %w", err)
	}
	if s.Cycles, err = collect(ctx, tx, func(r pgx.Row) (Cycle, error) {
		var c Cycle
		return c, r.Scan(&c.ID, &c.ProjectID, &c.Name, &c.StartsOn, &c.EndsOn, &c.Version)
	}, `SELECT id::text, project_id::text, name, starts_on, ends_on, version
		FROM cycles WHERE project_id = ANY($1::uuid[]) ORDER BY project_id, starts_on, id`, ids); err != nil {
		return Snapshot{}, fmt.Errorf("store: snapshot cycles: %w", err)
	}
	if s.Releases, err = collect(ctx, tx, func(r pgx.Row) (Release, error) {
		var rel Release
		return rel, r.Scan(rel.scanTargets()...)
	}, `SELECT `+releaseColumns+` FROM releases WHERE project_id = ANY($1::uuid[]) ORDER BY project_id, `+releaseOrder, ids); err != nil {
		return Snapshot{}, fmt.Errorf("store: snapshot releases: %w", err)
	}
	// Fields: the workspace-wide ones and those of the snapshot's projects.
	if s.Fields, err = collect(ctx, tx, scanField, `SELECT `+fieldColumns+` FROM fields f
		WHERE f.project_id IS NULL OR f.project_id = ANY($1::uuid[]) ORDER BY f.project_id NULLS FIRST, f.position, f.id`, ids); err != nil {
		return Snapshot{}, fmt.Errorf("store: snapshot fields: %w", err)
	}
	// Teams, views and favourites are workspace-wide: every team the
	// viewer can see, the views it can see except those of projects
	// outside the snapshot, and its own favourites.
	q = newVisibility(v)
	if s.Teams, err = collect(ctx, tx, scanTeam, `SELECT `+teamColumns+` FROM teams t WHERE `+q.team("t")+` ORDER BY t.key`, q.args...); err != nil {
		return Snapshot{}, fmt.Errorf("store: snapshot teams: %w", err)
	}
	q = newVisibility(v, ids)
	if s.Views, err = collect(ctx, tx, scanView, `SELECT `+viewColumns+` FROM views w
		WHERE (w.project_id IS NULL OR w.project_id = ANY($1::uuid[])) AND `+q.view("w")+` ORDER BY w.id`, q.args...); err != nil {
		return Snapshot{}, fmt.Errorf("store: snapshot views: %w", err)
	}
	q = newVisibility(v, nullUUID(v.ActorID))
	if s.Favorites, err = collect(ctx, tx, func(r pgx.Row) (Favorite, error) {
		var f Favorite
		return f, r.Scan(&f.Kind, &f.ID)
	}, `SELECT f.kind, f.target_id::text FROM favorites f WHERE f.actor_id = $1 AND `+q.favoriteVisible("f")+` ORDER BY f.position`, q.args...); err != nil {
		return Snapshot{}, fmt.Errorf("store: snapshot favorites: %w", err)
	}
	if s.Preferences, err = readPreferences(ctx, tx, v.ActorID, false); err != nil {
		return Snapshot{}, err
	}

	actors := map[string]bool{}
	add := func(ids ...*string) {
		for _, id := range ids {
			if id != nil && *id != "" {
				actors[*id] = true
			}
		}
	}
	if opts.Items {
		q := newVisibility(v, ids)
		if s.Items, err = collect(ctx, tx, scanItem, `SELECT `+itemColumns+` FROM items i JOIN projects p ON p.id = i.project_id
			WHERE i.project_id = ANY($1::uuid[]) AND `+q.item("i", "p")+` ORDER BY i.project_id, i.rank, i.number`, q.args...); err != nil {
			return Snapshot{}, fmt.Errorf("store: snapshot items: %w", err)
		}
		itemIDs := make([]string, len(s.Items))
		for i := range s.Items {
			it := &s.Items[i]
			itemIDs[i] = it.ID
			add(&it.CreatedBy, &it.AssigneeActorID)
		}
		if s.ItemLinks, err = collect(ctx, tx, func(r pgx.Row) (ItemLink, error) {
			var l ItemLink
			return l, r.Scan(&l.FromItemID, &l.ToItemID, &l.Kind)
		}, `SELECT from_item_id::text, to_item_id::text, kind FROM item_links
			WHERE from_item_id = ANY($1::uuid[]) AND to_item_id = ANY($1::uuid[])
			ORDER BY created_at, from_item_id, to_item_id, kind`, itemIDs); err != nil {
			return Snapshot{}, fmt.Errorf("store: snapshot links: %w", err)
		}
		if s.Attachments, err = collect(ctx, tx, func(r pgx.Row) (Attachment, error) {
			var a Attachment
			return a, r.Scan(&a.ID, &a.ItemID, &a.URL, &a.Name, &a.MIMEType, &a.PreviewURL, &a.SourceAppActorID, &a.CreatedBy, &a.CreatedAt)
		}, `SELECT id::text, item_id::text, url, name, mime_type, preview_url, source_app_actor_id::text, created_by::text, created_at
			FROM attachments WHERE item_id = ANY($1::uuid[]) ORDER BY item_id, created_at, id`, itemIDs); err != nil {
			return Snapshot{}, fmt.Errorf("store: snapshot attachments: %w", err)
		}
		for i := range s.Attachments {
			add(&s.Attachments[i].CreatedBy, s.Attachments[i].SourceAppActorID)
		}
		if opts.Comments {
			if s.Comments, err = collect(ctx, tx, scanComment, `SELECT `+commentColumns+` FROM comments c JOIN items i ON i.id = c.item_id
				WHERE c.item_id = ANY($1::uuid[]) ORDER BY c.item_id, c.created_at, c.id`, itemIDs); err != nil {
				return Snapshot{}, fmt.Errorf("store: snapshot comments: %w", err)
			}
			for i := range s.Comments {
				add(&s.Comments[i].AuthorID, &s.Comments[i].OnBehalfOfID)
			}
		}
	}

	actorIDs := make([]string, 0, len(actors))
	for id := range actors {
		actorIDs = append(actorIDs, id)
	}
	slices.Sort(actorIDs)
	if s.Actors, err = collect(ctx, tx, func(r pgx.Row) (Actor, error) {
		var a Actor
		return a, r.Scan(&a.ID, &a.Kind, &a.DisplayName, &a.Status)
	}, `SELECT id::text, kind, display_name, status FROM actors WHERE id = ANY($1::uuid[]) ORDER BY id`, actorIDs); err != nil {
		return Snapshot{}, fmt.Errorf("store: snapshot actors: %w", err)
	}
	return s, nil
}

// collect runs a query in tx and scans every row with scan.
func collect[T any](ctx context.Context, tx pgx.Tx, scan func(pgx.Row) (T, error), sql string, args ...any) ([]T, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (T, error) { return scan(r) })
}
