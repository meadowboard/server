package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ImportJob is an import (specs/export.md, Importing).
type ImportJob struct {
	ID              string
	ActorID         string
	OnBehalfOfID    string
	DryRun          bool
	Remap           bool
	ActorMap        map[string]string
	Status          string   // validating, applying, done or failed
	AppliedProjects []string // the projects already written
	Attempts        int
	Counts          map[string]int
	Problems        json.RawMessage // a JSON array of ImportProblem
	CreatedAt       time.Time
	FinishedAt      *time.Time
}

const importColumns = `id::text, actor_id::text, on_behalf_of_actor_id::text, dry_run, remap, actor_map, status, applied_projects::text[],
	attempts, counts, problems, created_at, finished_at`

func scanImport(r pgx.Row) (ImportJob, error) {
	var j ImportJob
	var actorMap, counts []byte
	err := r.Scan(&j.ID, &j.ActorID, &j.OnBehalfOfID, &j.DryRun, &j.Remap, &actorMap, &j.Status, &j.AppliedProjects,
		&j.Attempts, &counts, &j.Problems, &j.CreatedAt, &j.FinishedAt)
	if err == nil {
		err = json.Unmarshal(actorMap, &j.ActorMap)
	}
	if err == nil {
		err = json.Unmarshal(counts, &j.Counts)
	}
	return j, err
}

// InsertImport records a new import with its uploaded document
// (gzip-compressed), to be validated by the import worker.
func (tx *Tx) InsertImport(ctx context.Context, j ImportJob, document []byte) error {
	actorMap := j.ActorMap
	if actorMap == nil {
		actorMap = map[string]string{}
	}
	raw, err := json.Marshal(actorMap)
	if err != nil {
		return err
	}
	_, err = tx.tx.Exec(ctx, `INSERT INTO imports (id, actor_id, on_behalf_of_actor_id, dry_run, remap, actor_map, status, document, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, 'validating', $7, $8)`,
		j.ID, j.ActorID, j.OnBehalfOfID, j.DryRun, j.Remap, raw, document, j.CreatedAt)
	if err != nil {
		return fmt.Errorf("store: insert import: %w", err)
	}
	return nil
}

// GetImport returns an import, or ErrNotFound.
func (db *DB) GetImport(ctx context.Context, id string) (ImportJob, error) {
	j, err := scanImport(db.pool.QueryRow(ctx, `SELECT `+importColumns+` FROM imports WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return ImportJob{}, ErrNotFound
	}
	if err != nil {
		return ImportJob{}, fmt.Errorf("store: get import: %w", err)
	}
	return j, nil
}

// ImportDocument returns an unfinished import's document, gzip-compressed:
// the upload while validating, the prepared document while applying.
func (db *DB) ImportDocument(ctx context.Context, id string) ([]byte, error) {
	var doc []byte
	err := db.pool.QueryRow(ctx, `SELECT document FROM imports WHERE id = $1 AND document IS NOT NULL`, id).Scan(&doc)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: read import document: %w", err)
	}
	return doc, nil
}

// ClaimImport returns the oldest unfinished import that no other server is
// working on, and leases it until now+lease, or ErrNotFound when there is
// none. A claim counts as an attempt.
func (db *DB) ClaimImport(ctx context.Context, now time.Time, lease time.Duration) (ImportJob, error) {
	j, err := scanImport(db.pool.QueryRow(ctx, `UPDATE imports SET attempts = attempts + 1, lease_until = $2
		WHERE id = (SELECT id FROM imports WHERE finished_at IS NULL AND (lease_until IS NULL OR lease_until <= $1)
			ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING `+importColumns, now, now.Add(lease)))
	if errors.Is(err, pgx.ErrNoRows) {
		return ImportJob{}, ErrNotFound
	}
	if err != nil {
		return ImportJob{}, fmt.Errorf("store: claim import: %w", err)
	}
	return j, nil
}

// StartApplyingImport replaces a validated import's document with the
// prepared one and records what it will write.
func (tx *Tx) StartApplyingImport(ctx context.Context, id string, prepared []byte, counts map[string]int) error {
	raw, err := json.Marshal(counts)
	if err != nil {
		return err
	}
	if _, err := tx.tx.Exec(ctx, `UPDATE imports SET status = 'applying', document = $2, counts = $3 WHERE id = $1`, id, prepared, raw); err != nil {
		return fmt.Errorf("store: start applying import: %w", err)
	}
	return nil
}

// MarkProjectImported records that an import wrote a project, so a retry
// continues with the next one.
func (tx *Tx) MarkProjectImported(ctx context.Context, id, projectID string) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE imports SET applied_projects = array_append(applied_projects, $2::uuid) WHERE id = $1`,
		id, projectID); err != nil {
		return fmt.Errorf("store: mark project imported: %w", err)
	}
	return nil
}

// FinishImport ends an import as done or failed and deletes its document.
// problems is a JSON array of ImportProblem.
func (db *DB) FinishImport(ctx context.Context, id, status string, counts map[string]int, problems json.RawMessage, at time.Time) error {
	return db.InTx(ctx, func(tx *Tx) error { return tx.FinishImport(ctx, id, status, counts, problems, at) })
}

// FinishImport is DB.FinishImport inside a transaction, so the last
// writes of an import commit together with its end.
func (tx *Tx) FinishImport(ctx context.Context, id, status string, counts map[string]int, problems json.RawMessage, at time.Time) error {
	if counts == nil {
		counts = map[string]int{}
	}
	raw, err := json.Marshal(counts)
	if err != nil {
		return err
	}
	if problems == nil {
		problems = json.RawMessage(`[]`)
	}
	if _, err := tx.tx.Exec(ctx, `UPDATE imports SET status = $2, counts = $3, problems = $4, finished_at = $5, document = NULL, lease_until = NULL
		WHERE id = $1`, id, status, raw, []byte(problems), at); err != nil {
		return fmt.Errorf("store: finish import: %w", err)
	}
	return nil
}

// ImportExisting is what a workspace already holds of what a document
// asks about.
type ImportExisting struct {
	IDs         map[string]bool
	ProjectKeys map[string]bool
	TeamKeys    map[string]bool
	// InitiativeNames are the document's initiative names already in use,
	// lower-cased.
	InitiativeNames map[string]bool
	Actors          map[string]string // id -> kind
}

// entityTables are the tables whose ids an import may bring.
var entityTables = []string{"projects", "statuses", "labels", "cycles", "releases", "teams", "items", "comments", "attachments", "proposals", "project_updates", "item_templates", "initiatives", "documents", "worklogs", "project_links"}

// LookUpImport finds which of the given entity ids, project keys and team
// keys the workspace already uses, and the kinds of the given actors it
// has.
func (db *DB) LookUpImport(ctx context.Context, entityIDs, projectKeys, teamKeys, initiativeNames, actorIDs []string) (ImportExisting, error) {
	ex := ImportExisting{IDs: map[string]bool{}, ProjectKeys: map[string]bool{}, TeamKeys: map[string]bool{}, InitiativeNames: map[string]bool{}, Actors: map[string]string{}}
	set := func(m map[string]bool, sql string, args ...any) error {
		rows, err := db.pool.Query(ctx, sql, args...)
		if err != nil {
			return err
		}
		vals, err := pgx.CollectRows(rows, pgx.RowTo[string])
		for _, v := range vals {
			m[v] = true
		}
		return err
	}
	for _, t := range entityTables {
		if err := set(ex.IDs, `SELECT id::text FROM `+t+` WHERE id = ANY($1::uuid[])`, entityIDs); err != nil {
			return ImportExisting{}, fmt.Errorf("store: look up %s: %w", t, err)
		}
	}
	if err := set(ex.ProjectKeys, `SELECT key FROM projects WHERE key = ANY($1)`, projectKeys); err != nil {
		return ImportExisting{}, fmt.Errorf("store: look up project keys: %w", err)
	}
	if err := set(ex.TeamKeys, `SELECT key FROM teams WHERE key = ANY($1)`, teamKeys); err != nil {
		return ImportExisting{}, fmt.Errorf("store: look up team keys: %w", err)
	}
	if err := set(ex.InitiativeNames, `SELECT lower(name) FROM initiatives WHERE lower(name) = ANY($1)`, initiativeNames); err != nil {
		return ImportExisting{}, fmt.Errorf("store: look up initiative names: %w", err)
	}
	rows, err := db.pool.Query(ctx, `SELECT id::text, kind FROM actors WHERE id = ANY($1::uuid[])`, actorIDs)
	if err != nil {
		return ImportExisting{}, fmt.Errorf("store: look up actors: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, kind string
		if err := rows.Scan(&id, &kind); err != nil {
			return ImportExisting{}, fmt.Errorf("store: look up actors: %w", err)
		}
		ex.Actors[id] = kind
	}
	if err := rows.Err(); err != nil {
		return ImportExisting{}, fmt.Errorf("store: look up actors: %w", err)
	}
	return ex, nil
}

// The writes below keep everything the document says: ids, numbers,
// ranks, timestamps, versions and provenance. Callers append each
// entity's creation event, with the import's id, in the same transaction.

// ImportActor adds a disabled human without an account, for a person an
// imported document refers to.
func (tx *Tx) ImportActor(ctx context.Context, id, displayName string, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `INSERT INTO actors (id, kind, display_name, status, created_at, updated_at) VALUES ($1, 'human', $2, 'disabled', $3, $3)`,
		id, displayName, at); err != nil {
		return fmt.Errorf("store: import actor: %w", err)
	}
	return nil
}

// ImportTeam adds a team with its members, added by the importer.
func (tx *Tx) ImportTeam(ctx context.Context, t Team, addedBy string, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `INSERT INTO teams (id, key, name, description_md, color_token, icon, created_at, updated_at, version)
		VALUES ($1, $2, $3, $4, $5, $9, $6, $7, $8)`, t.ID, t.Key, t.Name, t.DescriptionMD, t.ColorToken, t.CreatedAt, t.UpdatedAt, t.Version, nullIfEmpty(t.Icon)); err != nil {
		return fmt.Errorf("store: import team: %w", err)
	}
	for _, a := range t.MemberActorIDs {
		if _, err := tx.tx.Exec(ctx, `INSERT INTO team_members (team_id, actor_id, added_by, created_at) VALUES ($1, $2, $3, $4)`,
			t.ID, a, addedBy, at); err != nil {
			return fmt.Errorf("store: import team member: %w", err)
		}
	}
	return nil
}

// ImportProject adds a project. Its item numbers continue after the
// highest imported one (see FinishImportedProject).
func (tx *Tx) ImportProject(ctx context.Context, p Project) error {
	features := p.Features
	if features == nil {
		features = []string{}
	}
	_, err := tx.tx.Exec(ctx, `INSERT INTO projects (id, key, name, visibility, description_md, lead_actor_id, features, team_id, archived_at,
			created_at, updated_at, version, icon, starts_on, target_on, state, estimate_scale, method)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)`,
		p.ID, p.Key, p.Name, p.Visibility, p.DescriptionMD, nullIfEmpty(p.LeadActorID), features, nullIfEmpty(p.TeamID), p.ArchivedAt,
		p.CreatedAt, p.UpdatedAt, p.Version, nullIfEmpty(p.Icon), p.StartsOn, p.TargetOn, projectState(p.State), estimateScale(p.EstimateScale), projectMethod(p.Method, features))
	if err != nil {
		return fmt.Errorf("store: import project: %w", err)
	}
	return nil
}

// FinishImportedProject sets a project's next item number after its
// highest item.
func (tx *Tx) FinishImportedProject(ctx context.Context, projectID string) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE projects SET next_item_number = greatest(next_item_number,
		(SELECT coalesce(max(number), 0) + 1 FROM items WHERE project_id = $1)) WHERE id = $1`, projectID); err != nil {
		return fmt.Errorf("store: finish imported project: %w", err)
	}
	return nil
}

// ImportStatus adds a status. Documents carry no timestamps for statuses,
// labels, cycles and releases, so they get at.
func (tx *Tx) ImportStatus(ctx context.Context, s Status, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `INSERT INTO statuses (id, project_id, name_key, name, category, position, wip_limit, created_at, updated_at, version)
		VALUES ($1, $2, $3, $4, $5, $6, $9, $7, $7, $8)`, s.ID, s.ProjectID, s.NameKey, s.Name, s.Category, s.Position, at, s.Version, s.WIPLimit); err != nil {
		return fmt.Errorf("store: import status: %w", err)
	}
	return nil
}

// ImportLabel adds a label.
func (tx *Tx) ImportLabel(ctx context.Context, l Label, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `INSERT INTO labels (id, project_id, name, color_token, description, parent_label_id, created_at, updated_at, version)
		VALUES ($1, $2, $3, $4, $7, $8, $5, $5, $6)`, l.ID, l.ProjectID, l.Name, l.ColorToken, at, l.Version, l.Description, l.ParentLabelID); err != nil {
		return fmt.Errorf("store: import label: %w", err)
	}
	return nil
}

// ImportCycle adds a cycle.
func (tx *Tx) ImportCycle(ctx context.Context, c Cycle, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `INSERT INTO cycles (id, project_id, name, starts_on, ends_on, goal, created_at, updated_at, version)
		VALUES ($1, $2, $3, $4, $5, $8, $6, $6, $7)`, c.ID, c.ProjectID, c.Name, c.StartsOn, c.EndsOn, at, c.Version, c.Goal); err != nil {
		return fmt.Errorf("store: import cycle: %w", err)
	}
	return nil
}

// ImportRelease adds a release.
func (tx *Tx) ImportRelease(ctx context.Context, r Release, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `INSERT INTO releases (id, project_id, name, description_md, starts_on, target_on, released_at, created_at, updated_at, version)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8, $9)`, r.ID, r.ProjectID, r.Name, r.DescriptionMD, r.StartsOn, r.TargetOn, r.ReleasedAt, at, r.Version); err != nil {
		return fmt.Errorf("store: import release: %w", err)
	}
	return nil
}

// statusChangedAt is when an imported item entered its status: as the
// export document says, else when the item was created. It is never
// outside created_at to updated_at.
func statusChangedAt(it Item) time.Time {
	switch {
	case it.StatusChangedAt.IsZero() || it.StatusChangedAt.Before(it.CreatedAt):
		return it.CreatedAt
	case it.StatusChangedAt.After(it.UpdatedAt):
		return it.UpdatedAt
	}
	return it.StatusChangedAt
}

// ImportItem adds an item with its labels, custom field values and
// acceptance criteria. Its
// parent must be imported first.
func (tx *Tx) ImportItem(ctx context.Context, it Item) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO items (id, project_id, number, title, body_md, status_id, priority, assignee_actor_id, cycle_id,
			release_id, parent_item_id, start_on, due_on, estimate, rank, confidential, embargo_until, created_by, created_at, updated_at, version, status_changed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22)`,
		it.ID, it.ProjectID, it.Number, it.Title, it.BodyMD, it.StatusID, it.Priority, nullIfEmpty(it.AssigneeActorID), nullIfEmpty(it.CycleID),
		nullIfEmpty(it.ReleaseID), nullIfEmpty(it.ParentItemID), it.StartOn, it.DueOn, it.Estimate, it.Rank, it.Confidential, it.EmbargoUntil,
		it.CreatedBy, it.CreatedAt, it.UpdatedAt, it.Version, statusChangedAt(it))
	if err != nil {
		return fmt.Errorf("store: import item: %w", err)
	}
	for _, l := range it.LabelIDs {
		if _, err := tx.tx.Exec(ctx, `INSERT INTO item_labels (item_id, label_id, created_at) VALUES ($1, $2, $3)`, it.ID, l, it.UpdatedAt); err != nil {
			return fmt.Errorf("store: import item label: %w", err)
		}
	}
	for namespace, fields := range it.CustomFields {
		for key, value := range fields {
			raw, err := json.Marshal(value)
			if err != nil {
				return err
			}
			if _, err := tx.tx.Exec(ctx, `INSERT INTO custom_field_values (item_id, namespace, key, value, updated_at) VALUES ($1, $2, $3, $4, $5)`,
				it.ID, namespace, key, raw, it.UpdatedAt); err != nil {
				return fmt.Errorf("store: import custom field value: %w", err)
			}
		}
	}
	for _, c := range it.Criteria {
		if err := tx.AddCriterion(ctx, it.ID, c, it.UpdatedAt); err != nil {
			return err
		}
	}
	return nil
}

// ImportProjectUpdate adds a project update.
func (tx *Tx) ImportProjectUpdate(ctx context.Context, u ProjectUpdate) error {
	if _, err := tx.tx.Exec(ctx, `INSERT INTO project_updates (id, project_id, author_actor_id, on_behalf_of_actor_id, health, body_md, created_at, updated_at, version)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7, $8)`, u.ID, u.ProjectID, u.AuthorID, u.OnBehalfOfID, u.Health, u.BodyMD, u.CreatedAt, max(u.Version, 1)); err != nil {
		return fmt.Errorf("store: import project update: %w", err)
	}
	return nil
}

// ImportItemTemplate adds an item template with its labels.
func (tx *Tx) ImportItemTemplate(ctx context.Context, t ItemTemplate) error {
	if err := tx.InsertItemTemplate(ctx, t); err != nil {
		return fmt.Errorf("store: import item template: %w", err)
	}
	return nil
}

// ImportInitiative adds an initiative with its projects.
func (tx *Tx) ImportInitiative(ctx context.Context, in Initiative, at time.Time) error {
	if err := tx.InsertInitiative(ctx, in); err != nil {
		return fmt.Errorf("store: import initiative: %w", err)
	}
	for _, p := range in.ProjectIDs {
		if _, err := tx.AddInitiativeProject(ctx, in.ID, p, at); err != nil {
			return fmt.Errorf("store: import initiative: %w", err)
		}
	}
	return nil
}

// ImportComment adds a comment.
func (tx *Tx) ImportComment(ctx context.Context, c Comment) error {
	updated := c.CreatedAt
	if c.EditedAt != nil {
		updated = *c.EditedAt
	}
	if c.ResolvedAt != nil && c.ResolvedAt.After(updated) {
		updated = *c.ResolvedAt
	}
	if _, err := tx.tx.Exec(ctx, `INSERT INTO comments (id, item_id, parent_comment_id, author_actor_id, on_behalf_of_actor_id, body_md, edited_at, created_at, updated_at, version,
		resolved_at, resolved_by_actor_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`, c.ID, c.ItemID, c.ParentID, c.AuthorID, c.OnBehalfOfID, c.BodyMD, c.EditedAt, c.CreatedAt, updated, max(c.Version, 1),
		c.ResolvedAt, c.ResolvedBy); err != nil {
		return fmt.Errorf("store: import comment: %w", err)
	}
	return nil
}

// ImportItemAccess grants an actor explicit access to an item.
func (tx *Tx) ImportItemAccess(ctx context.Context, itemID, actorID, grantedBy string, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `INSERT INTO item_access (item_id, actor_id, granted_by, created_at) VALUES ($1, $2, $3, $4)`,
		itemID, actorID, grantedBy, at); err != nil {
		return fmt.Errorf("store: import item access: %w", err)
	}
	return nil
}

// ImportReaction adds an actor's reaction to a comment.
func (tx *Tx) ImportReaction(ctx context.Context, commentID, actorID, emoji string, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `INSERT INTO comment_reactions (comment_id, actor_id, emoji, created_at) VALUES ($1, $2, $3, $4)`,
		commentID, actorID, emoji, at); err != nil {
		return fmt.Errorf("store: import reaction: %w", err)
	}
	return nil
}

// ImportProposal adds a proposal.
func (tx *Tx) ImportProposal(ctx context.Context, p Proposal) error {
	evidence := p.Evidence
	if evidence == nil {
		evidence = json.RawMessage(`{}`)
	}
	updated := p.CreatedAt
	if p.ReviewedAt != nil {
		updated = *p.ReviewedAt
	}
	_, err := tx.tx.Exec(ctx, `INSERT INTO proposals (id, project_id, item_id, proposer_actor_id, on_behalf_of_actor_id, mutation_name, mutation_version,
			mutation_args, base_item_version, evidence, rationale_md, status, reviewed_by, reviewed_at, review_note_md, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)`,
		p.ID, p.ProjectID, nullIfEmpty(p.ItemID), p.ProposerID, p.OnBehalfOfID, p.MutationName, p.MutationVersion, []byte(p.MutationArgs),
		p.BaseItemVersion, []byte(evidence), p.RationaleMD, p.Status, nullIfEmpty(p.ReviewedBy), p.ReviewedAt, p.ReviewNoteMD, p.CreatedAt, updated)
	if err != nil {
		return fmt.Errorf("store: import proposal: %w", err)
	}
	return nil
}

// ImportedEvent is an event from an imported document, kept as history.
type ImportedEvent struct {
	SubjectID  string
	ItemID     string // the item it is about, if any
	OccurredAt time.Time
	Event      json.RawMessage // the source event
}

// AddImportedEvents stores an import's events as read-only history, in
// document order after those already stored.
func (tx *Tx) AddImportedEvents(ctx context.Context, importID string, events []ImportedEvent, at time.Time) error {
	var next int
	if err := tx.tx.QueryRow(ctx, `SELECT coalesce(max(position), -1) + 1 FROM imported_events WHERE import_id = $1`, importID).Scan(&next); err != nil {
		return fmt.Errorf("store: add imported events: %w", err)
	}
	for i, e := range events {
		if _, err := tx.tx.Exec(ctx, `INSERT INTO imported_events (import_id, position, subject_id, item_id, occurred_at, event, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, importID, next+i, e.SubjectID, nullIfEmpty(e.ItemID), e.OccurredAt, []byte(e.Event), at); err != nil {
			return fmt.Errorf("store: add imported event: %w", err)
		}
	}
	return nil
}

// HistoryCursor is the position after which ItemHistory continues.
type HistoryCursor struct {
	OccurredAt time.Time
	ImportID   string
	Position   int
}

// HistoryEvent is an imported event in an item's history.
type HistoryEvent struct {
	ImportID   string
	Position   int
	OccurredAt time.Time
	Event      json.RawMessage
}

// ItemHistory returns up to limit events that imports brought for an
// item, newest first, after the cursor (nil for the newest). The caller
// has checked that the viewer can see the item. The rules of the live
// timeline apply: comment events need comments:read, item.access_* events
// explicit access, and link events a visible other item.
func (db *DB) ItemHistory(ctx context.Context, v Viewer, itemID string, after *HistoryCursor, limit int) ([]HistoryEvent, error) {
	q := newVisibility(v, itemID)
	where := `h.item_id = $1`
	if !v.has("comments:read") {
		where += ` AND h.event->>'type' NOT LIKE 'comment.%'`
	}
	where += ` AND (h.event->>'type' NOT LIKE 'item.access\_%' OR EXISTS (SELECT 1 FROM items i WHERE i.id = h.item_id AND ` + q.explicit("i") + `))`
	where += ` AND (h.event->>'type' NOT IN ('item.link_added', 'item.link_removed') OR EXISTS (SELECT 1 FROM items o JOIN projects op ON op.id = o.project_id
		WHERE o.id::text = CASE WHEN h.subject_id = $1 THEN h.event->'payload'->>'to_item_id' ELSE h.subject_id::text END AND ` + q.item("o", "op") + `))`
	if after != nil {
		where += ` AND (h.occurred_at, h.import_id, h.position) < (` + q.arg(after.OccurredAt) + `, ` + q.arg(after.ImportID) + `::uuid, ` + q.arg(after.Position) + `)`
	}
	rows, err := db.pool.Query(ctx, `SELECT h.import_id::text, h.position, h.occurred_at, h.event FROM imported_events h WHERE `+where+`
		ORDER BY h.occurred_at DESC, h.import_id DESC, h.position DESC LIMIT `+q.arg(limit), q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: item history: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (HistoryEvent, error) {
		var h HistoryEvent
		err := r.Scan(&h.ImportID, &h.Position, &h.OccurredAt, &h.Event)
		return h, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: item history: %w", err)
	}
	return out, nil
}
