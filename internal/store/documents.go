package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Document is a long-form page that belongs to a project.
type Document struct {
	ID          string
	ProjectID   string
	Title       string
	BodyMD      string
	CreatedByID string
	UpdatedByID string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Version     int64
}

const documentColumns = `d.id::text, d.project_id::text, d.title, d.body_md, d.created_by_actor_id::text,
	d.updated_by_actor_id::text, d.created_at, d.updated_at, d.version`

func scanDocument(row pgx.Row) (Document, error) {
	var d Document
	err := row.Scan(&d.ID, &d.ProjectID, &d.Title, &d.BodyMD, &d.CreatedByID, &d.UpdatedByID, &d.CreatedAt, &d.UpdatedAt, &d.Version)
	return d, err
}

// InsertDocument stores a new document.
func (tx *Tx) InsertDocument(ctx context.Context, d Document) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO documents (id, project_id, title, body_md, created_by_actor_id, updated_by_actor_id, created_at, updated_at, version)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		d.ID, d.ProjectID, d.Title, d.BodyMD, d.CreatedByID, d.UpdatedByID, d.CreatedAt, d.UpdatedAt, max(d.Version, 1))
	if err != nil {
		return fmt.Errorf("store: insert document: %w", err)
	}
	return nil
}

// UpdateDocument writes a document's title and body, records who changed
// it and when, and bumps its version. It returns the new version.
func (tx *Tx) UpdateDocument(ctx context.Context, d Document) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE documents SET title = $2, body_md = $3, updated_by_actor_id = $4, updated_at = $5, version = version + 1
		WHERE id = $1 RETURNING version`, d.ID, d.Title, d.BodyMD, d.UpdatedByID, d.UpdatedAt).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("store: update document: %w", err)
	}
	return version, nil
}

// LockDocument returns a document of a project the viewer can see and
// locks it until the transaction ends, or ErrNotFound.
func (tx *Tx) LockDocument(ctx context.Context, v Viewer, id string) (Document, error) {
	q := newVisibility(v, id)
	d, err := scanDocument(tx.tx.QueryRow(ctx, `SELECT `+documentColumns+` FROM documents d
		JOIN projects p ON p.id = d.project_id WHERE d.id = $1 AND `+q.project("p")+` FOR UPDATE OF d`, q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Document{}, ErrNotFound
	}
	if err != nil {
		return Document{}, fmt.Errorf("store: lock document: %w", err)
	}
	return d, nil
}

// DeleteDocument deletes a document.
func (tx *Tx) DeleteDocument(ctx context.Context, id string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM documents WHERE id = $1`, id); err != nil {
		return fmt.Errorf("store: delete document: %w", err)
	}
	return nil
}

// GetDocument returns a document of a project the viewer can see, or
// ErrNotFound.
func (db *DB) GetDocument(ctx context.Context, v Viewer, id string) (Document, error) {
	q := newVisibility(v, id)
	d, err := scanDocument(db.pool.QueryRow(ctx, `SELECT `+documentColumns+` FROM documents d
		JOIN projects p ON p.id = d.project_id WHERE d.id = $1 AND `+q.project("p"), q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Document{}, ErrNotFound
	}
	if err != nil {
		return Document{}, fmt.Errorf("store: get document: %w", err)
	}
	return d, nil
}

// DocumentCursor is the position after which a page of documents starts.
type DocumentCursor struct {
	UpdatedAt time.Time
	ID        string
}

// ListDocuments returns the documents of a project the viewer can see,
// most recently changed first. It returns ErrNotFound when the project is
// not visible.
func (db *DB) ListDocuments(ctx context.Context, v Viewer, projectID string, after *DocumentCursor, limit int) ([]Document, error) {
	q := newVisibility(v, projectID)
	var visible bool
	if err := db.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM projects p WHERE p.id = $1 AND `+q.project("p")+`)`, q.args...).Scan(&visible); err != nil {
		return nil, fmt.Errorf("store: list documents: %w", err)
	}
	if !visible {
		return nil, ErrNotFound
	}
	q = newVisibility(v, projectID)
	where := "d.project_id = $1"
	if after != nil {
		where += " AND (d.updated_at, d.id) < (" + q.arg(after.UpdatedAt) + ", " + q.arg(after.ID) + "::uuid)"
	}
	rows, err := db.pool.Query(ctx, `SELECT `+documentColumns+` FROM documents d WHERE `+where+`
		ORDER BY d.updated_at DESC, d.id DESC LIMIT `+q.arg(limit), q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list documents: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Document, error) { return scanDocument(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list documents: %w", err)
	}
	return out, nil
}
