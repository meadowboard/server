package store

import (
	"context"
	"fmt"
	"time"
)

// The inserts below write rows only. Callers append the matching events in
// the same transaction (AGENTS.md, rule 5).

// InsertProject adds a project.
func (tx *Tx) InsertProject(ctx context.Context, p Project) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO projects (id, key, name, visibility, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $5)`,
		p.ID, p.Key, p.Name, p.Visibility, p.CreatedAt)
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
	_, err := tx.tx.Exec(ctx, `INSERT INTO statuses (id, project_id, name_key, name, category, position, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`, s.ID, s.ProjectID, s.NameKey, s.Name, s.Category, s.Position, at)
	if err != nil {
		return fmt.Errorf("store: insert status: %w", err)
	}
	return nil
}

// InsertLabel adds a label to a project.
func (tx *Tx) InsertLabel(ctx context.Context, l Label, at time.Time) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO labels (id, project_id, name, color_token, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $5)`,
		l.ID, l.ProjectID, l.Name, l.ColorToken, at)
	if err != nil {
		return fmt.Errorf("store: insert label: %w", err)
	}
	return nil
}

// InsertCycle adds a cycle to a project.
func (tx *Tx) InsertCycle(ctx context.Context, c Cycle, at time.Time) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO cycles (id, project_id, name, starts_on, ends_on, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $6)`,
		c.ID, c.ProjectID, c.Name, c.StartsOn, c.EndsOn, at)
	if err != nil {
		return fmt.Errorf("store: insert cycle: %w", err)
	}
	return nil
}

// SetProjectArchived archives a project at the given time, or unarchives it
// when at is nil, and bumps its version.
func (tx *Tx) SetProjectArchived(ctx context.Context, id string, at *time.Time, now time.Time) error {
	tag, err := tx.tx.Exec(ctx, `UPDATE projects SET archived_at = $2, updated_at = $3, version = version + 1 WHERE id = $1`, id, at, now)
	if err != nil {
		return fmt.Errorf("store: set project archived: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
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
	_, err := tx.tx.Exec(ctx, `INSERT INTO items (id, project_id, number, title, body_md, status_id, priority, assignee_actor_id, cycle_id,
			parent_item_id, rank, confidential, embargo_until, created_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $15)`,
		it.ID, it.ProjectID, it.Number, it.Title, it.BodyMD, it.StatusID, it.Priority, nullIfEmpty(it.AssigneeActorID), nullIfEmpty(it.CycleID),
		nullIfEmpty(it.ParentItemID), it.Rank, it.Confidential, it.EmbargoUntil, it.CreatedBy, it.CreatedAt)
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
