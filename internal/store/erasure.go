package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/meadowboard/server/internal/domain"
)

// erasureEvents are the events that record an erasure.
const erasureEvents = `('item.erased', 'comment.erased', 'document.erased', 'project_update.erased', 'actor.erased')`

// Erasure is what EraseContent erases: a deleted item with everything
// that belonged to it, or one deleted comment, document or project update.
type Erasure struct {
	Kind string // item, comment, document or project_update
	ID   string
}

// DeletedContent is an item, comment, document or project update that only
// the event log remembers.
type DeletedContent struct {
	Subject Subject // with the project it was in last
	ItemID  string  // the item of a comment
	Erased  bool    // nothing happened to it since it was erased
}

// GetDeletedContent returns an item or comment that no longer exists. It
// returns ErrNotFound when there never was one.
func (tx *Tx) GetDeletedContent(ctx context.Context, kind, id string) (DeletedContent, error) {
	d := DeletedContent{Subject: Subject{Kind: kind, ID: id}}
	err := tx.tx.QueryRow(ctx, `SELECT coalesce(e.subject_project_id::text, ''), coalesce((SELECT c.payload->'comment'->>'item_id' FROM events c
			WHERE c.subject_kind = 'comment' AND c.subject_id = $2 AND c.type = 'comment.created' LIMIT 1), ''), e.type IN `+erasureEvents+`
		FROM events e WHERE e.subject_kind = $1 AND e.subject_id = $2 ORDER BY e.seq DESC LIMIT 1`, kind, id).Scan(&d.Subject.ProjectID, &d.ItemID, &d.Erased)
	if errors.Is(err, pgx.ErrNoRows) {
		return DeletedContent{}, ErrNotFound
	}
	if err != nil {
		return DeletedContent{}, fmt.Errorf("store: deleted content: %w", err)
	}
	return d, nil
}

// LockErasure makes other erasures in this workspace wait until the
// transaction ends.
func (tx *Tx) LockErasure(ctx context.Context) error {
	if _, err := tx.tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", erasureLockKey); err != nil {
		return fmt.Errorf("store: lock erasure: %w", err)
	}
	return nil
}

// erasureLockKey serialises erasures in one workspace database. The value
// is arbitrary but must never change.
const erasureLockKey int64 = 0x6d62_6572_6173_6531 // "mberase1"

// EraseContent erases the text of deleted content from the event
// log and from everything else that still holds a copy of it
// (specs/erasure.md). It is the only code that changes stored events. The
// caller appends the event that records the erasure in the same
// transaction, and then calls DiscardExportFiles.
func (tx *Tx) EraseContent(ctx context.Context, e Erasure, at time.Time) error {
	subjects, err := tx.erasedSubjects(ctx, e)
	if err != nil {
		return err
	}
	// The events of the subjects, and the notification events that carry a
	// copy of one.
	if err := tx.eraseEvents(ctx, domain.ErasePayload, at, `(subject_kind IN ('item', 'comment', 'attachment', 'worklog', 'proposal', 'document', 'project_update') AND subject_id = ANY($1::uuid[]))
			OR (type = 'notification.created' AND payload->'notification'->'event'->'subject'->>'id' = ANY($1::text[]))`, subjects); err != nil {
		return err
	}
	where, args := `subject_id = ANY($1::uuid[])`, []any{subjects}
	if e.Kind == "item" {
		where, args = where+` OR item_id = $2`, append(args, e.ID)
	}
	if err := tx.eraseImportedEvents(ctx, domain.ErasePayload, at, where, args...); err != nil {
		return err
	}
	if _, err := tx.tx.Exec(ctx, `DELETE FROM proposals WHERE id = ANY($1::uuid[])`, subjects); err != nil {
		return fmt.Errorf("store: erase proposals: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `UPDATE mutation_results SET current_values = jsonb_build_object('version', current_values->'version')
		WHERE subject_id = $1 AND current_values IS NOT NULL`, e.ID); err != nil {
		return fmt.Errorf("store: erase conflict results: %w", err)
	}
	return nil
}

// erasedSubjects returns the ids of every subject whose events the erasure
// covers. For an item these are the item, its comments, attachments and
// worklogs, deleted with it or before it, and the proposals about it,
// including the one that created it. For a comment they are the comment
// and the proposals to add, edit or delete it. Documents and project
// updates can't be proposed, so they are only themselves.
func (tx *Tx) erasedSubjects(ctx context.Context, e Erasure) ([]string, error) {
	if e.Kind == "document" || e.Kind == "project_update" {
		return []string{e.ID}, nil
	}
	query := `SELECT $1::uuid::text
		UNION SELECT subject_id::text FROM events WHERE type IN ('comment.created', 'attachment.added', 'worklog.logged')
			AND coalesce(payload->'comment', payload->'attachment', payload->'worklog')->>'item_id' = $1::uuid::text
		UNION SELECT subject_id::text FROM events WHERE type = 'proposal.created'
			AND $1::uuid::text IN (payload->'proposal'->>'item_id', payload->'proposal'->'mutation'->'args'->>'item_id')
		UNION SELECT id::text FROM proposals WHERE $1::uuid::text IN (item_id::text, mutation_args->>'item_id')
		UNION SELECT subject_id::text FROM imported_events WHERE item_id = $1::uuid AND event->>'type' NOT LIKE 'item.%'`
	if e.Kind == "comment" {
		query = `SELECT $1::uuid::text
		UNION SELECT subject_id::text FROM events WHERE type = 'proposal.created'
			AND payload->'proposal'->'mutation'->'args'->>'comment_id' = $1::uuid::text
		UNION SELECT id::text FROM proposals WHERE mutation_args->>'comment_id' = $1::uuid::text
		UNION SELECT subject_id::text FROM imported_events WHERE event->>'type' = 'proposal.created'
			AND event->'payload'->'proposal'->'mutation'->'args'->>'comment_id' = $1::uuid::text`
	}
	rows, err := tx.tx.Query(ctx, query, e.ID)
	if err != nil {
		return nil, fmt.Errorf("store: erased subjects: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: erased subjects: %w", err)
	}
	return ids, nil
}

type erasableEvent struct {
	seq         int64
	eventType   string
	payload     []byte
	hasEvidence bool
}

// eraser returns an event payload without what is erased.
type eraser func(eventType string, payload json.RawMessage) (json.RawMessage, error)

// eraseEvents erases the payloads and evidence of the events that match
// where. Events that hold nothing to erase are left alone.
func (tx *Tx) eraseEvents(ctx context.Context, erase eraser, at time.Time, where string, args ...any) error {
	rows, err := tx.tx.Query(ctx, `SELECT seq, type, payload, evidence IS NOT NULL FROM events WHERE `+where, args...)
	if err != nil {
		return fmt.Errorf("store: events to erase: %w", err)
	}
	events, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (erasableEvent, error) {
		var e erasableEvent
		return e, r.Scan(&e.seq, &e.eventType, &e.payload, &e.hasEvidence)
	})
	if err != nil {
		return fmt.Errorf("store: events to erase: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `SELECT set_config('meadowboard.erasing', 'on', true)`); err != nil {
		return fmt.Errorf("store: declare erasure: %w", err)
	}
	for _, e := range events {
		erased, changed, err := erasePayload(erase, e.eventType, e.payload)
		if err != nil {
			return err
		}
		if !changed && !e.hasEvidence {
			continue
		}
		if _, err := tx.tx.Exec(ctx, `UPDATE events SET payload = $2, evidence = NULL, erased_at = $3 WHERE seq = $1`, e.seq, erased, at); err != nil {
			return fmt.Errorf("store: erase event %d: %w", e.seq, err)
		}
	}
	if _, err := tx.tx.Exec(ctx, `SELECT set_config('meadowboard.erasing', 'off', true)`); err != nil {
		return fmt.Errorf("store: end erasure: %w", err)
	}
	return nil
}

// eraseImportedEvents does the same for the history imports brought.
func (tx *Tx) eraseImportedEvents(ctx context.Context, erase eraser, at time.Time, where string, args ...any) error {
	rows, err := tx.tx.Query(ctx, `SELECT import_id::text, position, event FROM imported_events WHERE `+where, args...)
	if err != nil {
		return fmt.Errorf("store: imported events to erase: %w", err)
	}
	type row struct {
		importID string
		position int
		event    []byte
	}
	history, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var h row
		return h, r.Scan(&h.importID, &h.position, &h.event)
	})
	if err != nil {
		return fmt.Errorf("store: imported events to erase: %w", err)
	}
	for _, h := range history {
		var event map[string]json.RawMessage
		var eventType string
		if err := json.Unmarshal(h.event, &event); err != nil {
			return fmt.Errorf("store: erase imported event: %w", err)
		}
		if err := json.Unmarshal(event["type"], &eventType); err != nil {
			return fmt.Errorf("store: erase imported event: %w", err)
		}
		erased, changed, err := erasePayload(erase, eventType, event["payload"])
		if err != nil {
			return err
		}
		if !changed {
			continue
		}
		event["payload"] = erased
		if event["erased_at"], err = json.Marshal(at.UTC()); err != nil {
			return err
		}
		raw, err := json.Marshal(event)
		if err != nil {
			return err
		}
		if _, err := tx.tx.Exec(ctx, `UPDATE imported_events SET event = $3 WHERE import_id = $1 AND position = $2`, h.importID, h.position, raw); err != nil {
			return fmt.Errorf("store: erase imported event: %w", err)
		}
	}
	return nil
}

// erasePayload returns the payload without its text, and whether there was
// any.
func erasePayload(erase eraser, eventType string, payload []byte) (json.RawMessage, bool, error) {
	var before any
	if err := json.Unmarshal(payload, &before); err != nil {
		return nil, false, fmt.Errorf("store: erase %s: %w", eventType, err)
	}
	canonical, err := json.Marshal(before)
	if err != nil {
		return nil, false, err
	}
	erased, err := erase(eventType, canonical)
	if err != nil {
		return nil, false, err
	}
	return erased, !bytes.Equal(canonical, erased), nil
}

// DiscardExportFiles deletes the file of every finished export, which may
// hold a copy of what was erased. Call it after appending the erasure's
// event: an export that finishes at the same time then either finished
// before and is discarded here, or sees the event and is refused
// (FinishExport).
func (tx *Tx) DiscardExportFiles(ctx context.Context, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE exports SET document = NULL, expires_at = least(expires_at, $1) WHERE document IS NOT NULL`, at); err != nil {
		return fmt.Errorf("store: discard export files: %w", err)
	}
	return nil
}
