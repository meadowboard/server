package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// ExportJob is an export (specs/export.md).
type ExportJob struct {
	ID            string
	ActorID       string
	OnBehalfOfID  string
	Role          string
	Scopes        []string
	AllScopes     bool
	Projects      []string // nil for every project the caller can see
	IncludeEvents bool
	Status        string // running, ready or failed
	Attempts      int
	Seq           *int64
	Counts        map[string]int
	HasDocument   bool
	DownloadKey   []byte
	CreatedAt     time.Time
	ReadyAt       *time.Time
	ExpiresAt     *time.Time
}

// Viewer returns the viewer the export reads as.
func (j ExportJob) Viewer(now time.Time) Viewer {
	return Viewer{ActorID: j.ActorID, PrincipalID: j.OnBehalfOfID, Role: j.Role, Scopes: j.Scopes, AllScopes: j.AllScopes, Now: now}
}

const exportColumns = `id::text, actor_id::text, on_behalf_of_actor_id::text, role, scopes, all_scopes, projects::text[], include_events,
	status, attempts, seq, counts, document IS NOT NULL, download_key, created_at, ready_at, expires_at`

func scanExport(r pgx.Row) (ExportJob, error) {
	var j ExportJob
	var counts []byte
	err := r.Scan(&j.ID, &j.ActorID, &j.OnBehalfOfID, &j.Role, &j.Scopes, &j.AllScopes, &j.Projects, &j.IncludeEvents,
		&j.Status, &j.Attempts, &j.Seq, &counts, &j.HasDocument, &j.DownloadKey, &j.CreatedAt, &j.ReadyAt, &j.ExpiresAt)
	if err == nil && counts != nil {
		err = json.Unmarshal(counts, &j.Counts)
	}
	return j, err
}

// InsertExport records a new running export. The caller appends
// export.created in the same transaction.
func (tx *Tx) InsertExport(ctx context.Context, j ExportJob) error {
	scopes := j.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	_, err := tx.tx.Exec(ctx, `INSERT INTO exports (id, actor_id, on_behalf_of_actor_id, role, scopes, all_scopes, projects, include_events,
			status, download_key, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7::uuid[], $8, 'running', $9, $10)`,
		j.ID, j.ActorID, j.OnBehalfOfID, j.Role, scopes, j.AllScopes, j.Projects, j.IncludeEvents, j.DownloadKey, j.CreatedAt)
	if err != nil {
		return fmt.Errorf("store: insert export: %w", err)
	}
	return nil
}

// GetExport returns an export, or ErrNotFound.
func (db *DB) GetExport(ctx context.Context, id string) (ExportJob, error) {
	j, err := scanExport(db.pool.QueryRow(ctx, `SELECT `+exportColumns+` FROM exports WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return ExportJob{}, ErrNotFound
	}
	if err != nil {
		return ExportJob{}, fmt.Errorf("store: get export: %w", err)
	}
	return j, nil
}

// ExportDocument returns a ready export's gzip-compressed document, or
// ErrNotFound when it has none (yet, or any more).
func (db *DB) ExportDocument(ctx context.Context, id string) ([]byte, error) {
	var doc []byte
	err := db.pool.QueryRow(ctx, `SELECT document FROM exports WHERE id = $1 AND document IS NOT NULL`, id).Scan(&doc)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: read export document: %w", err)
	}
	return doc, nil
}

// ClaimExport returns the oldest running export that no other server is
// building, and leases it until now+lease, or ErrNotFound when there is
// none. A claim counts as an attempt.
func (db *DB) ClaimExport(ctx context.Context, now time.Time, lease time.Duration) (ExportJob, error) {
	j, err := scanExport(db.pool.QueryRow(ctx, `UPDATE exports SET attempts = attempts + 1, lease_until = $2
		WHERE id = (SELECT id FROM exports WHERE status = 'running' AND (lease_until IS NULL OR lease_until <= $1)
			ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING `+exportColumns, now, now.Add(lease)))
	if errors.Is(err, pgx.ErrNoRows) {
		return ExportJob{}, ErrNotFound
	}
	if err != nil {
		return ExportJob{}, fmt.Errorf("store: claim export: %w", err)
	}
	return j, nil
}

// ErrExportOutdated means content was erased while an export was being
// made, so its document may hold a copy and must be built again.
var ErrExportOutdated = errors.New("store: content was erased since the export was read")

// FinishExport stores a built export's document, read at seq. The caller
// appends export.ready in the same transaction. It returns
// ErrExportOutdated when content was erased since (specs/erasure.md).
func (tx *Tx) FinishExport(ctx context.Context, id string, seq int64, counts map[string]int, document []byte, at, expiresAt time.Time) error {
	raw, err := json.Marshal(counts)
	if err != nil {
		return err
	}
	// Erasures append their event under the same lock, so none can slip in
	// between this check and the commit.
	if _, err := tx.tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", eventLogLockKey); err != nil {
		return fmt.Errorf("store: lock event log: %w", err)
	}
	var outdated bool
	if err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events WHERE seq > $1 AND type IN `+erasureEvents+`)`, seq).Scan(&outdated); err != nil {
		return fmt.Errorf("store: finish export: %w", err)
	}
	if outdated {
		return ErrExportOutdated
	}
	if _, err := tx.tx.Exec(ctx, `UPDATE exports SET status = 'ready', seq = $2, counts = $3, document = $4, ready_at = $5, expires_at = $6,
		lease_until = NULL WHERE id = $1`, id, seq, raw, document, at, expiresAt); err != nil {
		return fmt.Errorf("store: finish export: %w", err)
	}
	return nil
}

// FailExport marks an export failed.
func (db *DB) FailExport(ctx context.Context, id string) error {
	if _, err := db.pool.Exec(ctx, `UPDATE exports SET status = 'failed', lease_until = NULL WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: fail export: %w", err)
	}
	return nil
}

// DeleteExpiredExportFiles deletes the documents of exports that expired
// by now. The jobs stay.
func (db *DB) DeleteExpiredExportFiles(ctx context.Context, now time.Time) (int64, error) {
	tag, err := db.pool.Exec(ctx, `UPDATE exports SET document = NULL WHERE document IS NOT NULL AND expires_at <= $1`, now)
	if err != nil {
		return 0, fmt.Errorf("store: delete expired export files: %w", err)
	}
	return tag.RowsAffected(), nil
}

// ProjectMember is a project membership.
type ProjectMember struct {
	ProjectID string
	ActorID   string
}

// ItemAccessGrant is an explicit grant of access to an item.
type ItemAccessGrant struct {
	ItemID  string
	ActorID string
}

// ExportData is everything an export contains, read at one seq.
type ExportData struct {
	Snapshot
	ProjectMembers []ProjectMember
	ItemAccess     []ItemAccessGrant
	Teams          []Team // the teams of the projects
	Proposals      []Proposal
	ProjectUpdates []ProjectUpdate
	ItemTemplates  []ItemTemplate
	Initiatives    []Initiative // those with an exported project, listing only exported projects
	Documents      []Document
	Worklogs       []Worklog // on the exported items
	ProjectLinks   []ProjectLink
	Events         []Event // only with events
}

// ReadExport reads what the viewer may see in the projects (every
// project it can see when projectIDs is nil), at the event log's head.
func (db *DB) ReadExport(ctx context.Context, v Viewer, projectIDs []string, events bool) (ExportData, error) {
	tx, err := db.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return ExportData{}, fmt.Errorf("store: export: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if projectIDs == nil {
		q := newVisibility(v)
		if projectIDs, err = collect(ctx, tx, func(r pgx.Row) (string, error) {
			var id string
			return id, r.Scan(&id)
		}, `SELECT p.id::text FROM projects p WHERE `+q.project("p"), q.args...); err != nil {
			return ExportData{}, fmt.Errorf("store: export projects: %w", err)
		}
	}
	var d ExportData
	if d.Snapshot, err = takeSnapshot(ctx, tx, v, projectIDs, SnapshotOptions{Items: v.has("items:read"), Comments: v.has("items:read") && v.has("comments:read")}); err != nil {
		return ExportData{}, err
	}
	projects := make([]string, len(d.Projects))
	for i, p := range d.Projects {
		projects[i] = p.ID
	}
	items := make([]string, len(d.Items))
	for i, it := range d.Items {
		items[i] = it.ID
	}
	if d.Teams, err = collect(ctx, tx, scanTeam, `SELECT `+teamColumns+` FROM teams t
		WHERE t.id IN (SELECT team_id FROM projects WHERE id = ANY($1::uuid[])) ORDER BY t.key`, projects); err != nil {
		return ExportData{}, fmt.Errorf("store: export teams: %w", err)
	}
	if d.ProjectMembers, err = collect(ctx, tx, func(r pgx.Row) (ProjectMember, error) {
		var m ProjectMember
		return m, r.Scan(&m.ProjectID, &m.ActorID)
	}, `SELECT project_id::text, actor_id::text FROM project_members WHERE project_id = ANY($1::uuid[]) ORDER BY project_id, actor_id`, projects); err != nil {
		return ExportData{}, fmt.Errorf("store: export project members: %w", err)
	}
	if d.ItemAccess, err = collect(ctx, tx, func(r pgx.Row) (ItemAccessGrant, error) {
		var g ItemAccessGrant
		return g, r.Scan(&g.ItemID, &g.ActorID)
	}, `SELECT item_id::text, actor_id::text FROM item_access WHERE item_id = ANY($1::uuid[]) ORDER BY item_id, actor_id`, items); err != nil {
		return ExportData{}, fmt.Errorf("store: export item access: %w", err)
	}
	if v.has("items:read") {
		q := newVisibility(v, projects)
		if d.Proposals, err = collect(ctx, tx, scanProposal, `SELECT `+proposalColumns+` FROM proposals pr
			WHERE pr.project_id = ANY($1::uuid[]) AND `+q.proposal("pr")+` ORDER BY pr.id`, q.args...); err != nil {
			return ExportData{}, fmt.Errorf("store: export proposals: %w", err)
		}
	}
	if d.ProjectUpdates, err = collect(ctx, tx, scanProjectUpdate, `SELECT `+projectUpdateColumns+` FROM project_updates u
		WHERE u.project_id = ANY($1::uuid[]) ORDER BY u.id`, projects); err != nil {
		return ExportData{}, fmt.Errorf("store: export project updates: %w", err)
	}
	if d.ItemTemplates, err = collect(ctx, tx, scanItemTemplate, `SELECT `+itemTemplateColumns+` FROM item_templates t
		WHERE t.project_id = ANY($1::uuid[]) ORDER BY t.id`, projects); err != nil {
		return ExportData{}, fmt.Errorf("store: export item templates: %w", err)
	}
	if d.Documents, err = collect(ctx, tx, scanDocument, `SELECT `+documentColumns+` FROM documents d
		WHERE d.project_id = ANY($1::uuid[]) ORDER BY d.id`, projects); err != nil {
		return ExportData{}, fmt.Errorf("store: export documents: %w", err)
	}
	if d.Worklogs, err = collect(ctx, tx, scanWorklog, `SELECT `+worklogColumns+` FROM worklogs w JOIN items i ON i.id = w.item_id
		WHERE w.item_id = ANY($1::uuid[]) ORDER BY w.id`, items); err != nil {
		return ExportData{}, fmt.Errorf("store: export worklogs: %w", err)
	}
	if d.ProjectLinks, err = collect(ctx, tx, scanProjectLink, `SELECT `+projectLinkColumns+` FROM project_links l
		WHERE l.project_id = ANY($1::uuid[]) ORDER BY l.id`, projects); err != nil {
		return ExportData{}, fmt.Errorf("store: export project links: %w", err)
	}
	iq := newVisibility(v, projects)
	if d.Initiatives, err = collect(ctx, tx, scanInitiative, `SELECT `+iq.initiativeColumns()+` FROM initiatives i
		WHERE EXISTS (SELECT 1 FROM initiative_projects ip WHERE ip.initiative_id = i.id AND ip.project_id = ANY($1::uuid[])) ORDER BY i.id`, iq.args...); err != nil {
		return ExportData{}, fmt.Errorf("store: export initiatives: %w", err)
	}
	for i := range d.Initiatives {
		d.Initiatives[i].ProjectIDs = slices.DeleteFunc(d.Initiatives[i].ProjectIDs, func(id string) bool { return !slices.Contains(projects, id) })
	}
	if events {
		subjects := slices.Concat(projects, items)
		for _, c := range d.Comments {
			subjects = append(subjects, c.ID)
		}
		for _, a := range d.Attachments {
			subjects = append(subjects, a.ID)
		}
		for _, p := range d.Proposals {
			subjects = append(subjects, p.ID)
		}
		for _, s := range d.Statuses {
			subjects = append(subjects, s.ID)
		}
		for _, l := range d.Labels {
			subjects = append(subjects, l.ID)
		}
		for _, c := range d.Cycles {
			subjects = append(subjects, c.ID)
		}
		for _, r := range d.Releases {
			subjects = append(subjects, r.ID)
		}
		for _, u := range d.ProjectUpdates {
			subjects = append(subjects, u.ID)
		}
		for _, t := range d.ItemTemplates {
			subjects = append(subjects, t.ID)
		}
		for _, doc := range d.Documents {
			subjects = append(subjects, doc.ID)
		}
		for _, wl := range d.Worklogs {
			subjects = append(subjects, wl.ID)
		}
		for _, l := range d.ProjectLinks {
			subjects = append(subjects, l.ID)
		}
		for _, in := range d.Initiatives {
			subjects = append(subjects, in.ID)
		}
		q := newVisibility(v, subjects, d.Seq)
		if d.Events, err = collect(ctx, tx, func(r pgx.Row) (Event, error) {
			var er eventRow
			err := r.Scan(er.targets()...)
			return er.event(), err
		}, `SELECT `+eventColumns+` FROM events e WHERE e.subject_id = ANY($1::uuid[]) AND e.seq <= $2 AND `+q.eventVisible("e")+` ORDER BY e.seq`, q.args...); err != nil {
			return ExportData{}, fmt.Errorf("store: export events: %w", err)
		}
	}

	// Every actor the document refers to.
	ids := map[string]bool{}
	add := func(list ...string) {
		for _, id := range list {
			if id != "" {
				ids[id] = true
			}
		}
	}
	for _, a := range d.Actors {
		add(a.ID)
	}
	for _, m := range d.ProjectMembers {
		add(m.ActorID)
	}
	for _, t := range d.Teams {
		add(t.MemberActorIDs...)
	}
	for _, g := range d.ItemAccess {
		add(g.ActorID)
	}
	for _, p := range d.Proposals {
		add(p.ProposerID, p.OnBehalfOfID, p.ReviewedBy)
	}
	for _, u := range d.ProjectUpdates {
		add(u.AuthorID, u.OnBehalfOfID)
	}
	for _, doc := range d.Documents {
		add(doc.CreatedByID, doc.UpdatedByID)
	}
	for _, wl := range d.Worklogs {
		add(wl.ActorID, wl.OnBehalfOfID)
	}
	for _, l := range d.ProjectLinks {
		add(l.CreatedByID)
	}
	for _, t := range d.ItemTemplates {
		if t.AssigneeActorID != nil {
			add(*t.AssigneeActorID)
		}
	}
	for _, in := range d.Initiatives {
		if in.LeadActorID != nil {
			add(*in.LeadActorID)
		}
	}
	for _, c := range d.Comments {
		for _, r := range c.Reactions {
			add(r.ActorIDs...)
		}
	}
	for _, e := range d.Events {
		add(e.ActorID, e.OnBehalfOfID)
	}
	actorIDs := make([]string, 0, len(ids))
	for id := range ids {
		actorIDs = append(actorIDs, id)
	}
	if d.Actors, err = collect(ctx, tx, func(r pgx.Row) (Actor, error) {
		var a Actor
		return a, r.Scan(&a.ID, &a.Kind, &a.DisplayName, &a.Status)
	}, `SELECT id::text, kind, display_name, status FROM actors WHERE id = ANY($1::uuid[]) ORDER BY id`, actorIDs); err != nil {
		return ExportData{}, fmt.Errorf("store: export actors: %w", err)
	}
	return d, nil
}
