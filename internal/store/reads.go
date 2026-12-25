package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Project is a project row.
type Project struct {
	ID            string
	Key           string
	Name          string
	Visibility    string     // workspace, private or public
	Icon          string     // one emoji; empty for the default icon
	State         string     // planned, active, paused, completed or cancelled
	EstimateScale string     // points, fibonacci, tshirt or hours
	Method        string     // scrum, kanban or relay
	StartsOn      *time.Time // planned start day
	TargetOn      *time.Time // planned day to finish
	// DescriptionMD says what the project is for.
	DescriptionMD string
	LeadActorID   string   // empty without a lead
	Features      []string // cycles, releases, estimates; sorted
	TeamID        string   // empty without a team
	ArchivedAt    *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
	Version       int64
}

const projectColumns = `p.id::text, p.key, p.name, p.visibility, p.description_md, coalesce(p.lead_actor_id::text, ''),
	(SELECT coalesce(array_agg(f ORDER BY f), '{}') FROM unnest(p.features) f), coalesce(p.team_id::text, ''), p.archived_at, p.created_at, p.updated_at, p.version,
	coalesce(p.icon, ''), p.starts_on, p.target_on, p.state, p.estimate_scale, p.method`

func scanProject(row pgx.Row) (Project, error) {
	var p Project
	err := row.Scan(&p.ID, &p.Key, &p.Name, &p.Visibility, &p.DescriptionMD, &p.LeadActorID, &p.Features, &p.TeamID, &p.ArchivedAt, &p.CreatedAt, &p.UpdatedAt, &p.Version, &p.Icon, &p.StartsOn, &p.TargetOn, &p.State, &p.EstimateScale, &p.Method)
	return p, err
}

// GetProject returns a project the viewer can see, or ErrNotFound.
func (db *DB) GetProject(ctx context.Context, v Viewer, id string) (Project, error) {
	q := newVisibility(v, id)
	p, err := scanProject(db.pool.QueryRow(ctx, `SELECT `+projectColumns+` FROM projects p WHERE p.id = $1 AND `+q.project("p"), q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	if err != nil {
		return Project{}, fmt.Errorf("store: get project: %w", err)
	}
	return p, nil
}

// ListProjects returns up to limit projects the viewer can see, ordered by
// key, starting after afterKey. Archived projects are left out unless
// archived is true. A non-empty teamID keeps only that team's projects.
// An empty teamID or state matches every project.
func (db *DB) ListProjects(ctx context.Context, v Viewer, afterKey string, archived bool, teamID, state string, limit int) ([]Project, error) {
	q := newVisibility(v, afterKey, limit, archived, teamID, state)
	rows, err := db.pool.Query(ctx, `SELECT `+projectColumns+` FROM projects p
		WHERE p.key > $1 AND ($3 OR p.archived_at IS NULL) AND ($4 = '' OR p.team_id::text = $4) AND ($5 = '' OR p.state = $5) AND `+q.project("p")+` ORDER BY p.key LIMIT $2`, q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list projects: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Project, error) { return scanProject(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list projects: %w", err)
	}
	return out, nil
}

// Item is an item row with its label ids.
type Item struct {
	ID              string
	ProjectID       string
	Number          int
	Title           string
	BodyMD          string
	StatusID        string
	Priority        int
	AssigneeActorID string     // empty when unassigned
	CycleID         string     // empty when not in a cycle
	ReleaseID       string     // empty when not planned for a release
	ParentItemID    string     // empty for top-level items
	StartOn         *time.Time // a date, at midnight UTC; nil when not planned
	DueOn           *time.Time // a date, at midnight UTC; nil without a due date
	Estimate        *int       // nil when not estimated
	Rank            string
	Confidential    bool
	EmbargoUntil    *time.Time
	ArchivedAt      *time.Time // nil while the item is not archived
	// ClaimedBy is the actor holding a claim on the item, empty without
	// one; ClaimExpiresAt is when it lapses. A lapsed claim may linger.
	ClaimedBy      string
	ClaimExpiresAt *time.Time
	LabelIDs       []string // sorted
	// CustomFields holds custom field values by app id, then key.
	CustomFields map[string]map[string]any
	// Criteria are the item's acceptance criteria, in order.
	Criteria []Criterion
	// Recurrence is how the item repeats; nil when it doesn't.
	Recurrence *Recurrence
	CreatedBy  string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	// StatusChangedAt is when the item entered its current status.
	StatusChangedAt time.Time
	Version         int64
}

const itemColumns = `i.id::text, i.project_id::text, i.number, i.title, i.body_md, i.status_id::text, i.priority,
	coalesce(i.assignee_actor_id::text, ''), coalesce(i.cycle_id::text, ''), coalesce(i.release_id::text, ''), coalesce(i.parent_item_id::text, ''),
	i.start_on, i.due_on, i.estimate, i.rank, i.confidential, i.embargo_until, i.archived_at,
	(SELECT coalesce(array_agg(il.label_id::text ORDER BY il.label_id::text), '{}') FROM item_labels il WHERE il.item_id = i.id),
	i.created_by::text, i.created_at, i.updated_at, i.version, coalesce(i.claimed_by_actor_id::text, ''), i.claim_expires_at, ` + customFieldsColumn + `, ` + criteriaColumn + `, ` + recurrenceColumn + `,
	coalesce(i.status_changed_at, i.created_at)`

// recurrenceColumn is an item's recurrence as one JSON object, or null.
const recurrenceColumn = `CASE WHEN i.recurrence_frequency IS NULL THEN NULL ELSE jsonb_build_object(
	'frequency', i.recurrence_frequency, 'interval', i.recurrence_interval, 'anchor_on', i.recurrence_anchor_on) END`

// Recurrence is how an item repeats (specs/mutations/setItemRecurrence.md).
type Recurrence struct {
	Frequency string `json:"frequency"`
	Interval  int    `json:"interval"`
	AnchorOn  string `json:"anchor_on"` // YYYY-MM-DD
}

// customFieldsColumn is an item's custom field values as one JSON object
// by app id, then key.
const customFieldsColumn = `(SELECT coalesce(jsonb_object_agg(cf.namespace, cf.fields), '{}'::jsonb)
	FROM (SELECT namespace, jsonb_object_agg(key, value) AS fields FROM custom_field_values WHERE item_id = i.id GROUP BY namespace) cf)`

func scanItem(row pgx.Row) (Item, error) {
	var it Item
	err := row.Scan(it.scanTargets()...)
	return it, err
}

// scanTargets are the destinations for itemColumns, in order.
func (it *Item) scanTargets() []any {
	return []any{&it.ID, &it.ProjectID, &it.Number, &it.Title, &it.BodyMD, &it.StatusID, &it.Priority,
		&it.AssigneeActorID, &it.CycleID, &it.ReleaseID, &it.ParentItemID, &it.StartOn, &it.DueOn, &it.Estimate, &it.Rank, &it.Confidential, &it.EmbargoUntil, &it.ArchivedAt,
		&it.LabelIDs, &it.CreatedBy, &it.CreatedAt, &it.UpdatedAt, &it.Version, &it.ClaimedBy, &it.ClaimExpiresAt, &it.CustomFields, &it.Criteria, &it.Recurrence, &it.StatusChangedAt}
}

// GetItem returns an item the viewer can see, or ErrNotFound.
func (db *DB) GetItem(ctx context.Context, v Viewer, id string) (Item, error) {
	q := newVisibility(v, id)
	it, err := scanItem(db.pool.QueryRow(ctx, `SELECT `+itemColumns+` FROM items i JOIN projects p ON p.id = i.project_id
		WHERE i.id = $1 AND `+q.item("i", "p"), q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Item{}, ErrNotFound
	}
	if err != nil {
		return Item{}, fmt.Errorf("store: get item: %w", err)
	}
	return it, nil
}

// GetItemByRef returns the item with the given number in the project with
// the given key when the viewer can see it, or ErrNotFound. Keys are stored
// in upper case, so the key matches case-insensitively.
func (db *DB) GetItemByRef(ctx context.Context, v Viewer, key string, number int) (Item, error) {
	q := newVisibility(v, key, number)
	it, err := scanItem(db.pool.QueryRow(ctx, `SELECT `+itemColumns+` FROM items i JOIN projects p ON p.id = i.project_id
		WHERE p.key = upper($1) AND i.number = $2 AND `+q.item("i", "p"), q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Item{}, ErrNotFound
	}
	if err != nil {
		return Item{}, fmt.Errorf("store: get item by ref: %w", err)
	}
	return it, nil
}

// ItemCursor is the position after which ListItems continues.
type ItemCursor struct {
	Rank   string
	Number int
}

// ItemFilter narrows ListItems. Empty fields don't filter.
type ItemFilter struct {
	StatusID       string
	StatusCategory string
	AssigneeID     string
	LabelID        string
	CycleID        string
	ReleaseID      string
}

// ListItems returns up to limit items of a project that the viewer can
// see, in rank order, starting after the cursor (nil for the start).
func (db *DB) ListItems(ctx context.Context, v Viewer, projectID string, f ItemFilter, after *ItemCursor, limit int) ([]Item, error) {
	if after == nil {
		after = &ItemCursor{}
	}
	q := newVisibility(v, projectID, after.Rank, after.Number, limit)
	where := []string{`i.project_id = $1`, `(i.rank, i.number) > ($2::text COLLATE "C", $3)`, q.item("i", "p")}
	if f.StatusID != "" {
		where = append(where, "i.status_id = "+q.arg(f.StatusID)+"::uuid")
	}
	if f.StatusCategory != "" {
		where = append(where, "EXISTS (SELECT 1 FROM statuses s WHERE s.id = i.status_id AND s.category = "+q.arg(f.StatusCategory)+")")
	}
	if f.AssigneeID != "" {
		where = append(where, "i.assignee_actor_id = "+q.arg(f.AssigneeID)+"::uuid")
	}
	if f.LabelID != "" {
		where = append(where, "EXISTS (SELECT 1 FROM item_labels il WHERE il.item_id = i.id AND il.label_id = "+q.arg(f.LabelID)+"::uuid)")
	}
	if f.CycleID != "" {
		where = append(where, "i.cycle_id = "+q.arg(f.CycleID)+"::uuid")
	}
	if f.ReleaseID != "" {
		where = append(where, "i.release_id = "+q.arg(f.ReleaseID)+"::uuid")
	}
	rows, err := db.pool.Query(ctx, `SELECT `+itemColumns+` FROM items i JOIN projects p ON p.id = i.project_id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY i.rank, i.number LIMIT $4`, q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list items: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Item, error) { return scanItem(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list items: %w", err)
	}
	return out, nil
}

// ItemLink is a directed link between two items.
type ItemLink struct {
	FromItemID string
	ToItemID   string
	Kind       string // blocks, relates or duplicates
}

// ListItemLinks returns the links from and to an item where the viewer can
// see both items. The caller has checked that the viewer can see the item.
func (db *DB) ListItemLinks(ctx context.Context, v Viewer, itemID string) ([]ItemLink, error) {
	q := newVisibility(v, itemID)
	rows, err := db.pool.Query(ctx, `SELECT l.from_item_id::text, l.to_item_id::text, l.kind FROM item_links l
		JOIN items a ON a.id = l.from_item_id JOIN projects pa ON pa.id = a.project_id
		JOIN items b ON b.id = l.to_item_id JOIN projects pb ON pb.id = b.project_id
		WHERE (l.from_item_id = $1 OR l.to_item_id = $1) AND `+q.item("a", "pa")+` AND `+q.item("b", "pb")+`
		ORDER BY l.created_at, l.from_item_id, l.to_item_id, l.kind`, q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list item links: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ItemLink, error) {
		var l ItemLink
		err := r.Scan(&l.FromItemID, &l.ToItemID, &l.Kind)
		return l, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: list item links: %w", err)
	}
	return out, nil
}

// Attachment is a link to an external file on an item.
type Attachment struct {
	ID               string
	ItemID           string
	URL              string
	Name             string
	MIMEType         *string
	PreviewURL       *string
	SourceAppActorID *string
	CreatedBy        string
	CreatedAt        time.Time
}

// ListAttachments returns an item's attachments, oldest first, when the
// viewer can see the item.
func (db *DB) ListAttachments(ctx context.Context, v Viewer, itemID string) ([]Attachment, error) {
	q := newVisibility(v, itemID)
	rows, err := db.pool.Query(ctx, `SELECT a.id::text, a.item_id::text, a.url, a.name, a.mime_type, a.preview_url, a.source_app_actor_id::text,
			a.created_by::text, a.created_at
		FROM attachments a JOIN items i ON i.id = a.item_id JOIN projects p ON p.id = i.project_id
		WHERE a.item_id = $1 AND `+q.item("i", "p")+` ORDER BY a.created_at, a.id`, q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list attachments: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Attachment, error) {
		var a Attachment
		err := r.Scan(&a.ID, &a.ItemID, &a.URL, &a.Name, &a.MIMEType, &a.PreviewURL, &a.SourceAppActorID, &a.CreatedBy, &a.CreatedAt)
		return a, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: list attachments: %w", err)
	}
	return out, nil
}

// Status is a workflow status of a project.
type Status struct {
	ID        string
	ProjectID string
	NameKey   *string // set for default statuses
	Name      *string // set for custom names
	Category  string
	Position  int
	// WIPLimit is how many items the status should hold at most; nil for
	// no limit.
	WIPLimit *int
	Version  int64
}

// Label is a label of a project.
type Label struct {
	ID         string
	ProjectID  string
	Name       string
	ColorToken string
	// Description says what the label means; empty when not described.
	Description string
	// ParentLabelID is the label group this label belongs to; nil for a
	// top-level label.
	ParentLabelID *string
	Version       int64
}

// labelColumns reads a label for scanLabel.
const labelColumns = `id::text, project_id::text, name, color_token, description, parent_label_id::text, version`

func scanLabel(r pgx.Row) (Label, error) {
	var l Label
	return l, r.Scan(&l.ID, &l.ProjectID, &l.Name, &l.ColorToken, &l.Description, &l.ParentLabelID, &l.Version)
}

// Cycle is a time box of a project. Dates are calendar dates.
type Cycle struct {
	ID        string
	ProjectID string
	Name      string
	StartsOn  time.Time
	EndsOn    time.Time
	// Goal says what the cycle sets out to achieve; empty when it has none.
	Goal    string
	Version int64
}

// cycleColumns reads a cycle for scanCycle.
const cycleColumns = `id::text, project_id::text, name, starts_on, ends_on, goal, version`

func scanCycle(r pgx.Row) (Cycle, error) {
	var c Cycle
	return c, r.Scan(&c.ID, &c.ProjectID, &c.Name, &c.StartsOn, &c.EndsOn, &c.Goal, &c.Version)
}

// Release is a named delivery of a project. Dates are calendar dates.
type Release struct {
	ID            string
	ProjectID     string
	Name          string
	DescriptionMD string
	StartsOn      *time.Time
	TargetOn      *time.Time
	ReleasedAt    *time.Time
	Version       int64
}

const releaseColumns = `id::text, project_id::text, name, description_md, starts_on, target_on, released_at, version`

func (r *Release) scanTargets() []any {
	return []any{&r.ID, &r.ProjectID, &r.Name, &r.DescriptionMD, &r.StartsOn, &r.TargetOn, &r.ReleasedAt, &r.Version}
}

// releaseOrder lists unreleased releases first, by target day (those
// without one last), then released ones, newest first.
const releaseOrder = `released_at IS NOT NULL, CASE WHEN released_at IS NULL THEN target_on END NULLS LAST, released_at DESC, lower(name), id`

// ProjectWorkflow is a project's statuses (by position), labels (by name),
// cycles (by start date) and releases (see releaseOrder).
type ProjectWorkflow struct {
	Statuses []Status
	Labels   []Label
	Cycles   []Cycle
	Releases []Release
}

// GetProjectWorkflow returns the statuses, labels and cycles of a project
// the viewer can see, or ErrNotFound.
func (db *DB) GetProjectWorkflow(ctx context.Context, v Viewer, projectID string) (ProjectWorkflow, error) {
	if _, err := db.GetProject(ctx, v, projectID); err != nil {
		return ProjectWorkflow{}, err
	}
	var wf ProjectWorkflow
	rows, err := db.pool.Query(ctx, `SELECT id::text, project_id::text, name_key, name, category, position, wip_limit, version
		FROM statuses WHERE project_id = $1 ORDER BY position, id`, projectID)
	if err == nil {
		wf.Statuses, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Status, error) {
			var s Status
			err := r.Scan(&s.ID, &s.ProjectID, &s.NameKey, &s.Name, &s.Category, &s.Position, &s.WIPLimit, &s.Version)
			return s, err
		})
	}
	if err != nil {
		return ProjectWorkflow{}, fmt.Errorf("store: list statuses: %w", err)
	}
	rows, err = db.pool.Query(ctx, `SELECT `+labelColumns+` FROM labels WHERE project_id = $1 ORDER BY lower(name), id`, projectID)
	if err == nil {
		wf.Labels, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Label, error) { return scanLabel(r) })
	}
	if err != nil {
		return ProjectWorkflow{}, fmt.Errorf("store: list labels: %w", err)
	}
	rows, err = db.pool.Query(ctx, `SELECT `+cycleColumns+`
		FROM cycles WHERE project_id = $1 ORDER BY starts_on, id`, projectID)
	if err == nil {
		wf.Cycles, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Cycle, error) { return scanCycle(r) })
	}
	if err != nil {
		return ProjectWorkflow{}, fmt.Errorf("store: list cycles: %w", err)
	}
	rows, err = db.pool.Query(ctx, `SELECT `+releaseColumns+` FROM releases WHERE project_id = $1 ORDER BY `+releaseOrder, projectID)
	if err == nil {
		wf.Releases, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Release, error) {
			var rel Release
			return rel, r.Scan(rel.scanTargets()...)
		})
	}
	if err != nil {
		return ProjectWorkflow{}, fmt.Errorf("store: list releases: %w", err)
	}
	return wf, nil
}
