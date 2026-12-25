package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// The inserts below write rows only. Callers append the matching events in
// the same transaction (AGENTS.md, rule 5).

// InsertProject adds a project.
func (tx *Tx) InsertProject(ctx context.Context, p Project) error {
	if p.Features == nil {
		p.Features = []string{"cycles"} // the default for new projects
	}
	_, err := tx.tx.Exec(ctx, `INSERT INTO projects (id, key, name, visibility, description_md, lead_actor_id, features, team_id, icon, starts_on, target_on, state, estimate_scale, method, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $11, $12, $13, $14, $15, $10, $10)`,
		p.ID, p.Key, p.Name, p.Visibility, p.DescriptionMD, nullIfEmpty(p.LeadActorID), p.Features, nullIfEmpty(p.TeamID), nullIfEmpty(p.Icon), p.CreatedAt, p.StartsOn, p.TargetOn, projectState(p.State), estimateScale(p.EstimateScale), projectMethod(p.Method, p.Features))
	if err != nil {
		return fmt.Errorf("store: insert project: %w", err)
	}
	return nil
}

// AddProjectMember adds an actor to a project's members.
func (tx *Tx) AddProjectMember(ctx context.Context, projectID, actorID, addedBy string, at time.Time) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO project_members (project_id, actor_id, added_by, created_at) VALUES ($1, $2, $3, $4)`,
		projectID, actorID, addedBy, at)
	if err != nil {
		return fmt.Errorf("store: add project member: %w", err)
	}
	return nil
}

// InsertStatus adds a status to a project.
func (tx *Tx) InsertStatus(ctx context.Context, s Status, at time.Time) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO statuses (id, project_id, name_key, name, category, position, wip_limit, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $8, $7, $7)`, s.ID, s.ProjectID, s.NameKey, s.Name, s.Category, s.Position, at, s.WIPLimit)
	if err != nil {
		return fmt.Errorf("store: insert status: %w", err)
	}
	return nil
}

// InsertLabel adds a label to a project.
func (tx *Tx) InsertLabel(ctx context.Context, l Label, at time.Time) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO labels (id, project_id, name, color_token, description, parent_label_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $6, $7, $5, $5)`, l.ID, l.ProjectID, l.Name, l.ColorToken, at, l.Description, l.ParentLabelID)
	if err != nil {
		return fmt.Errorf("store: insert label: %w", err)
	}
	return nil
}

// InsertCycle adds a cycle to a project.
func (tx *Tx) InsertCycle(ctx context.Context, c Cycle, at time.Time) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO cycles (id, project_id, name, starts_on, ends_on, goal, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $7, $6, $6)`,
		c.ID, c.ProjectID, c.Name, c.StartsOn, c.EndsOn, at, c.Goal)
	if err != nil {
		return fmt.Errorf("store: insert cycle: %w", err)
	}
	return nil
}

// SetProjectArchived archives a project at the given time, or unarchives it
// when at is nil, and bumps its version.
func (tx *Tx) SetProjectArchived(ctx context.Context, id string, at *time.Time, now time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE projects SET archived_at = $2, updated_at = $3, version = version + 1 WHERE id = $1 RETURNING version`,
		id, at, now).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("store: set project archived: %w", err)
	}
	return version, nil
}

// TakeItemNumber returns the next item number of a project and advances
// the project's sequence. It locks the project row until the transaction
// ends, so numbers never repeat.
func (tx *Tx) TakeItemNumber(ctx context.Context, projectID string) (int, error) {
	var n int
	err := tx.tx.QueryRow(ctx, `UPDATE projects SET next_item_number = next_item_number + 1 WHERE id = $1 RETURNING next_item_number - 1`, projectID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: take item number: %w", err)
	}
	return n, nil
}

// InsertItem adds an item with its labels. CreatedAt is also its
// UpdatedAt, and its version is 1.
func (tx *Tx) InsertItem(ctx context.Context, it Item) error {
	var frequency, anchorOn *string
	var interval *int
	if r := it.Recurrence; r != nil {
		frequency, interval, anchorOn = &r.Frequency, &r.Interval, &r.AnchorOn
	}
	_, err := tx.tx.Exec(ctx, `INSERT INTO items (id, project_id, number, title, body_md, status_id, priority, assignee_actor_id, cycle_id,
			release_id, parent_item_id, start_on, due_on, estimate, rank, confidential, embargo_until, created_by, created_at, updated_at,
			recurrence_frequency, recurrence_interval, recurrence_anchor_on, status_changed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $19, $20, $21, $22, $19)`,
		it.ID, it.ProjectID, it.Number, it.Title, it.BodyMD, it.StatusID, it.Priority, nullIfEmpty(it.AssigneeActorID), nullIfEmpty(it.CycleID),
		nullIfEmpty(it.ReleaseID), nullIfEmpty(it.ParentItemID), it.StartOn, it.DueOn, it.Estimate, it.Rank, it.Confidential, it.EmbargoUntil, it.CreatedBy, it.CreatedAt,
		frequency, interval, anchorOn)
	if err != nil {
		return fmt.Errorf("store: insert item: %w", err)
	}
	for _, l := range it.LabelIDs {
		if _, err := tx.tx.Exec(ctx, `INSERT INTO item_labels (item_id, label_id, created_at) VALUES ($1, $2, $3)`, it.ID, l, it.CreatedAt); err != nil {
			return fmt.Errorf("store: insert item label: %w", err)
		}
	}
	return nil
}

// InsertItemLink links two items.
func (tx *Tx) InsertItemLink(ctx context.Context, l ItemLink, at time.Time) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO item_links (from_item_id, to_item_id, kind, created_at) VALUES ($1, $2, $3, $4)`,
		l.FromItemID, l.ToItemID, l.Kind, at)
	if err != nil {
		return fmt.Errorf("store: insert item link: %w", err)
	}
	return nil
}

// InsertAttachment adds an attachment to an item.
func (tx *Tx) InsertAttachment(ctx context.Context, a Attachment) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO attachments (id, item_id, source_app_actor_id, url, name, mime_type, preview_url, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		a.ID, a.ItemID, a.SourceAppActorID, a.URL, a.Name, a.MIMEType, a.PreviewURL, a.CreatedBy, a.CreatedAt)
	if err != nil {
		return fmt.Errorf("store: insert attachment: %w", err)
	}
	return nil
}

// LockItem returns an item the viewer can see and locks its row until the
// transaction ends, or ErrNotFound.
func (tx *Tx) LockItem(ctx context.Context, v Viewer, id string) (Item, error) {
	q := newVisibility(v, id)
	it, err := scanItem(tx.tx.QueryRow(ctx, `SELECT `+itemColumns+` FROM items i JOIN projects p ON p.id = i.project_id
		WHERE i.id = $1 AND `+q.item("i", "p")+` FOR UPDATE OF i`, q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Item{}, ErrNotFound
	}
	if err != nil {
		return Item{}, fmt.Errorf("store: lock item: %w", err)
	}
	return it, nil
}

// LockProject returns a project the viewer can see and locks its row
// until the transaction ends, or ErrNotFound.
func (tx *Tx) LockProject(ctx context.Context, v Viewer, id string) (Project, error) {
	q := newVisibility(v, id)
	p, err := scanProject(tx.tx.QueryRow(ctx, `SELECT `+projectColumns+` FROM projects p WHERE p.id = $1 AND `+q.project("p")+` FOR UPDATE`, q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	if err != nil {
		return Project{}, fmt.Errorf("store: lock project: %w", err)
	}
	return p, nil
}

// ItemChanges are the fields of an item to change. Nil fields stay.
type ItemChanges struct {
	Title           *string
	BodyMD          *string
	Priority        *int
	StatusID        *string
	AssigneeActorID **string    // a nil inner pointer clears the assignee
	CycleID         **string    // a nil inner pointer clears the cycle
	ReleaseID       **string    // a nil inner pointer clears the release
	ParentItemID    **string    // a nil inner pointer clears the parent
	StartOn         **time.Time // a nil inner pointer clears the start day
	DueOn           **time.Time // a nil inner pointer clears the due day
	Estimate        **int       // a nil inner pointer clears the estimate
	Rank            *string
	ArchivedAt      **time.Time // a nil inner pointer restores an archived item
	// Claim sets the claim's holder and expiry together; a nil inner
	// pointer releases it.
	Claim **Claim
	// Recurrence sets how the item repeats; a nil inner pointer stops it.
	Recurrence **Recurrence
	// KeepStatusChangedAt keeps status_changed_at when StatusID is set,
	// for a status change that is not the item's own (a deleted status's
	// items moving to its replacement).
	KeepStatusChangedAt bool
}

// Claim is an actor's claim on an item, until it expires.
type Claim struct {
	ActorID   string
	ExpiresAt time.Time
}

// UpdateItem applies changes to an item, bumps its version and returns
// the new version.
func (tx *Tx) UpdateItem(ctx context.Context, id string, c ItemChanges, at time.Time) (int64, error) {
	sets := []string{"updated_at = $2", "version = version + 1"}
	args := []any{id, at}
	set := func(column string, v any) {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s = $%d", column, len(args)))
	}
	if c.Title != nil {
		set("title", *c.Title)
	}
	if c.BodyMD != nil {
		set("body_md", *c.BodyMD)
	}
	if c.Priority != nil {
		set("priority", *c.Priority)
	}
	if c.StatusID != nil {
		// Callers set a status only when it changes, so the item enters it
		// now.
		set("status_id", *c.StatusID)
		if !c.KeepStatusChangedAt {
			sets = append(sets, "status_changed_at = $2")
		}
	}
	if c.AssigneeActorID != nil {
		set("assignee_actor_id", *c.AssigneeActorID)
	}
	if c.CycleID != nil {
		set("cycle_id", *c.CycleID)
	}
	if c.ReleaseID != nil {
		set("release_id", *c.ReleaseID)
	}
	if c.ParentItemID != nil {
		set("parent_item_id", *c.ParentItemID)
	}
	if c.StartOn != nil {
		set("start_on", *c.StartOn)
	}
	if c.DueOn != nil {
		set("due_on", *c.DueOn)
	}
	if c.Estimate != nil {
		set("estimate", *c.Estimate)
	}
	if c.Rank != nil {
		set("rank", *c.Rank)
	}
	if c.ArchivedAt != nil {
		set("archived_at", *c.ArchivedAt)
	}
	if c.Recurrence != nil {
		if r := *c.Recurrence; r == nil {
			set("recurrence_frequency", nil)
			set("recurrence_interval", nil)
			set("recurrence_anchor_on", nil)
		} else {
			set("recurrence_frequency", r.Frequency)
			set("recurrence_interval", r.Interval)
			set("recurrence_anchor_on", r.AnchorOn)
		}
	}
	if c.Claim != nil {
		if *c.Claim == nil {
			set("claimed_by_actor_id", nil)
			set("claim_expires_at", nil)
		} else {
			set("claimed_by_actor_id", (*c.Claim).ActorID)
			set("claim_expires_at", (*c.Claim).ExpiresAt)
		}
	}
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE items SET `+strings.Join(sets, ", ")+` WHERE id = $1 RETURNING version`, args...).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("store: update item: %w", err)
	}
	return version, nil
}

// StatusProject returns the project a status belongs to. ok is false when the status does not exist.
func (tx *Tx) StatusProject(ctx context.Context, statusID string) (projectID string, ok bool, err error) {
	err = tx.tx.QueryRow(ctx, `SELECT project_id::text FROM statuses WHERE id = $1`, statusID).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("store: status project: %w", err)
	}
	return projectID, true, nil
}

// FirstStatusInCategory returns the id of the project's first status (by
// position) in category, or "" when it has none.
func (tx *Tx) FirstStatusInCategory(ctx context.Context, projectID, category string) (string, error) {
	var id string
	err := tx.tx.QueryRow(ctx, `SELECT id::text FROM statuses WHERE project_id = $1 AND category = $2 ORDER BY position, id LIMIT 1`, projectID, category).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("store: first status: %w", err)
	}
	return id, nil
}

// ProjectOfEntity returns the project of a label or cycle, and whether it
// exists. table is labels or cycles.
func (tx *Tx) ProjectOfEntity(ctx context.Context, table, id string) (string, bool, error) {
	if table != "labels" && table != "cycles" && table != "releases" {
		return "", false, fmt.Errorf("store: ProjectOfEntity: unknown table %q", table)
	}
	var projectID string
	err := tx.tx.QueryRow(ctx, `SELECT project_id::text FROM `+table+` WHERE id = $1`, id).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("store: project of %s: %w", table, err)
	}
	return projectID, true, nil
}

// LastRank returns the greatest rank in a project, or "" when it has no
// items.
func (tx *Tx) LastRank(ctx context.Context, projectID string) (string, error) {
	var r *string
	if err := tx.tx.QueryRow(ctx, `SELECT max(rank) FROM items WHERE project_id = $1`, projectID).Scan(&r); err != nil {
		return "", fmt.Errorf("store: last rank: %w", err)
	}
	if r == nil {
		return "", nil
	}
	return *r, nil
}

// Author identifies who made a change: the actor and the principal it
// acted for. The three-way checks ignore an author's own changes, so a
// client's queued mutations never conflict with each other.
type Author struct {
	ActorID      string
	OnBehalfOfID string
}

// notByAuthor is the events filter that leaves out the author's own
// changes; its placeholders are $a and $b.
func notByAuthor(a, b int) string {
	return fmt.Sprintf(" AND NOT (actor_id = $%d AND on_behalf_of_actor_id = $%d)", a, b)
}

// ItemFieldChangedSince reports whether someone other than by changed field
// on the item after version base. It answers the three-way check of
// non-commutative mutations.
func (tx *Tx) ItemFieldChangedSince(ctx context.Context, itemID string, base int64, field string, by Author) (bool, error) {
	var changed bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events
		WHERE subject_kind = 'item' AND subject_id = $1 AND type IN ('item.updated', 'item.confidentiality_changed')
		AND (payload->>'version')::bigint > $2 AND payload->'changes' ? $3`+notByAuthor(4, 5)+`)`,
		itemID, base, field, by.ActorID, by.OnBehalfOfID).Scan(&changed)
	if err != nil {
		return false, fmt.Errorf("store: item field changed: %w", err)
	}
	return changed, nil
}

// ItemChangedSince reports whether anyone other than by changed the item
// in any way after version base.
func (tx *Tx) ItemChangedSince(ctx context.Context, itemID string, base int64, by Author) (bool, error) {
	var changed bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events
		WHERE subject_kind = 'item' AND subject_id = $1
		AND (payload->>'version')::bigint > $2`+notByAuthor(3, 4)+`)`,
		itemID, base, by.ActorID, by.OnBehalfOfID).Scan(&changed)
	if err != nil {
		return false, fmt.Errorf("store: item changed: %w", err)
	}
	return changed, nil
}

// AddItemLabel adds a label to an item and reports whether the item did
// not have it yet.
func (tx *Tx) AddItemLabel(ctx context.Context, itemID, labelID string, at time.Time) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `INSERT INTO item_labels (item_id, label_id, created_at) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, itemID, labelID, at)
	if err != nil {
		return false, fmt.Errorf("store: add item label: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// RemoveItemLabel removes a label from an item and reports whether the
// item had it.
func (tx *Tx) RemoveItemLabel(ctx context.Context, itemID, labelID string) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `DELETE FROM item_labels WHERE item_id = $1 AND label_id = $2`, itemID, labelID)
	if err != nil {
		return false, fmt.Errorf("store: remove item label: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// IsAncestorOrSelf reports whether ancestorID is itemID or one of its
// ancestors along parent_item_id.
func (tx *Tx) IsAncestorOrSelf(ctx context.Context, ancestorID, itemID string) (bool, error) {
	var found bool
	err := tx.tx.QueryRow(ctx, `WITH RECURSIVE up (id, parent_item_id) AS (
			SELECT id, parent_item_id FROM items WHERE id = $2
			UNION SELECT i.id, i.parent_item_id FROM items i JOIN up ON i.id = up.parent_item_id
		)
		SELECT EXISTS (SELECT 1 FROM up WHERE id = $1)`, ancestorID, itemID).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("store: is ancestor: %w", err)
	}
	return found, nil
}

// RankAfter returns the smallest rank in a project greater than after
// (the first rank when after is ""), ignoring one item, or "" when there
// is none.
func (tx *Tx) RankAfter(ctx context.Context, projectID, after, exceptItemID string) (string, error) {
	var r *string
	err := tx.tx.QueryRow(ctx, `SELECT min(rank) FROM items WHERE project_id = $1 AND id <> $2 AND rank > $3`,
		projectID, exceptItemID, after).Scan(&r)
	if err != nil {
		return "", fmt.Errorf("store: rank after: %w", err)
	}
	if r == nil {
		return "", nil
	}
	return *r, nil
}

// ChildItems returns the ids of an item's children, in id order.
func (tx *Tx) ChildItems(ctx context.Context, itemID string) ([]string, error) {
	rows, err := tx.tx.Query(ctx, `SELECT id::text FROM items WHERE parent_item_id = $1 ORDER BY id`, itemID)
	if err != nil {
		return nil, fmt.Errorf("store: child items: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: child items: %w", err)
	}
	return ids, nil
}

// MoveItem moves an item to another project with a new number, rank and
// status, and drops what belonged to the old project: labels, cycle and
// parent. It returns the new version.
func (tx *Tx) MoveItem(ctx context.Context, id, projectID string, number int, rank, statusID string, at time.Time) (int64, error) {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM item_labels WHERE item_id = $1`, id); err != nil {
		return 0, fmt.Errorf("store: move item: %w", err)
	}
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE items SET project_id = $2, number = $3, rank = $4, status_id = $5, cycle_id = NULL, release_id = NULL,
		parent_item_id = NULL, updated_at = $6, version = version + 1,
		status_changed_at = CASE WHEN status_id IS DISTINCT FROM $5::uuid THEN $6 ELSE status_changed_at END WHERE id = $1 RETURNING version`,
		id, projectID, number, rank, statusID, at).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("store: move item: %w", err)
	}
	return version, nil
}

// DeleteItem deletes an item with its comments, attachments, labels,
// links and proposals. Its children must have been detached first.
func (tx *Tx) DeleteItem(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM items WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: delete item: %w", err)
	}
	return nil
}

// WasDeleted reports whether a <kind>.deleted event exists for the
// subject.
func (tx *Tx) WasDeleted(ctx context.Context, kind, id string) (bool, error) {
	return tx.WasRemoved(ctx, kind, id, kind+".deleted")
}

// WasRemoved reports whether an event of eventType exists for the
// subject.
func (tx *Tx) WasRemoved(ctx context.Context, kind, id, eventType string) (bool, error) {
	var removed bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events WHERE subject_kind = $1 AND subject_id = $2 AND type = $3)`,
		kind, id, eventType).Scan(&removed)
	if err != nil {
		return false, fmt.Errorf("store: was removed: %w", err)
	}
	return removed, nil
}

// ItemOfChildDeleted reports whether the comment, attachment or worklog (kind) was
// created on an item that has since been deleted, which deletes it too
// without an event of its own.
func (tx *Tx) ItemOfChildDeleted(ctx context.Context, kind, id string) (bool, error) {
	var gone bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events c JOIN events d
		ON d.subject_kind = 'item' AND d.type = 'item.deleted' AND d.subject_id::text = coalesce(c.payload->'comment', c.payload->'attachment', c.payload->'worklog')->>'item_id'
		WHERE c.subject_kind = $1 AND c.subject_id = $2 AND c.type IN ('comment.created', 'attachment.added', 'worklog.logged'))`, kind, id).Scan(&gone)
	if err != nil {
		return false, fmt.Errorf("store: item of child deleted: %w", err)
	}
	return gone, nil
}

// StatusCategory returns the category of a status.
func (tx *Tx) StatusCategory(ctx context.Context, statusID string) (string, error) {
	var category string
	if err := tx.tx.QueryRow(ctx, `SELECT category FROM statuses WHERE id = $1`, statusID).Scan(&category); err != nil {
		return "", fmt.Errorf("store: status category: %w", err)
	}
	return category, nil
}

// projectMethod is a project's method. Unset, it is scrum for a project
// with cycles and kanban otherwise, as for projects that existed before
// methods did.
func projectMethod(method string, features []string) string {
	if method != "" {
		return method
	}
	if slices.Contains(features, "cycles") {
		return "scrum"
	}
	return "kanban"
}

// estimateScale is a project's estimate scale, points unless set.
func estimateScale(s string) string {
	if s == "" {
		return "points"
	}
	return s
}

// projectState is a project's state, active unless set.
func projectState(s string) string {
	if s == "" {
		return "active"
	}
	return s
}
