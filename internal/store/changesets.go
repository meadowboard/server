package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ChangeSet is a group of configuration mutations drafted together and
// applied together (specs/change-sets.md).
type ChangeSet struct {
	ID           string
	Title        string
	RationaleMD  *string
	AuthorID     string
	OnBehalfOfID string
	Status       string          // open, applied or discarded
	Steps        json.RawMessage // [{name, version, args}]
	Aliases      json.RawMessage // {alias: id}
	Evidence     json.RawMessage // nil when none was given
	// Source is the playbook and answers the steps were rendered from, as
	// the author recorded them; nil when none was given.
	Source json.RawMessage
	// AppliedBy, AppliedAt and AppliedConfigVersion are set once applied.
	AppliedBy            string
	AppliedAt            *time.Time
	AppliedConfigVersion *int64
	// InverseSteps undo an applied change set, last step first; nil when
	// it is not applied.
	InverseSteps json.RawMessage
	// AppliedSteps is what each step did when the change set was applied
	// ([{index, name, irreversible, items_affected, effects}]); nil when
	// it is not applied or was applied before this was kept.
	AppliedSteps json.RawMessage
	// RevertsID is the applied change set this one undoes, if any.
	RevertsID string
	CreatedAt time.Time
	UpdatedAt time.Time
	Version   int64
}

const changeSetColumns = `cs.id::text, cs.title, cs.rationale_md, cs.author_actor_id::text, cs.on_behalf_of_actor_id::text,
	cs.status, cs.steps, cs.aliases, cs.evidence, cs.source, coalesce(cs.applied_by_actor_id::text, ''), cs.applied_at, cs.applied_config_version,
	cs.inverse_steps, cs.applied_steps, coalesce(cs.reverts_change_set_id::text, ''), cs.created_at, cs.updated_at, cs.version`

func scanChangeSet(row pgx.Row) (ChangeSet, error) {
	var c ChangeSet
	err := row.Scan(&c.ID, &c.Title, &c.RationaleMD, &c.AuthorID, &c.OnBehalfOfID, &c.Status, &c.Steps, &c.Aliases, &c.Evidence, &c.Source,
		&c.AppliedBy, &c.AppliedAt, &c.AppliedConfigVersion, &c.InverseSteps, &c.AppliedSteps, &c.RevertsID, &c.CreatedAt, &c.UpdatedAt, &c.Version)
	return c, err
}

// changeSet returns the predicate for change sets the viewer can see:
// every one for owners and admins, otherwise those the viewer's actor or
// principal wrote, and those an agent wrote for the viewer's principal.
func (q *visibility) changeSet(cs string) string {
	if q.v.ActorID == "" {
		return "false"
	}
	if q.admin() {
		return "true"
	}
	return `(` + cs + `.author_actor_id IN ` + q.actors() + ` OR ` + cs + `.on_behalf_of_actor_id = ` + q.arg(q.v.principal()) + `::uuid)`
}

// InsertChangeSet stores a new open change set.
func (tx *Tx) InsertChangeSet(ctx context.Context, c ChangeSet) error {
	aliases := c.Aliases
	if len(aliases) == 0 {
		aliases = json.RawMessage(`{}`)
	}
	var evidence any
	if len(c.Evidence) > 0 {
		evidence = []byte(c.Evidence)
	}
	_, err := tx.tx.Exec(ctx, `INSERT INTO change_sets (id, title, rationale_md, author_actor_id, on_behalf_of_actor_id, status,
			steps, aliases, evidence, source, reverts_change_set_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, 'open', $6, $7, $8, $9, $10, $11, $11)`,
		c.ID, c.Title, c.RationaleMD, c.AuthorID, c.OnBehalfOfID, []byte(c.Steps), []byte(aliases), evidence, nullJSON(c.Source), nullIfEmpty(c.RevertsID), c.CreatedAt)
	if err != nil {
		return fmt.Errorf("store: insert change set: %w", err)
	}
	return nil
}

// ChangeSetParties returns who wrote a change set and the person it was
// drafted for (the author when a person drafted it), or ErrNotFound.
func (tx *Tx) ChangeSetParties(ctx context.Context, id string) (author, onBehalfOf string, err error) {
	err = tx.tx.QueryRow(ctx, `SELECT author_actor_id::text, on_behalf_of_actor_id::text FROM change_sets WHERE id = $1`, id).Scan(&author, &onBehalfOf)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("store: change set parties: %w", err)
	}
	return author, onBehalfOf, nil
}

// ChangeSetTitle returns a change set's title, whoever may see it, or
// ErrNotFound.
func (db *DB) ChangeSetTitle(ctx context.Context, id string) (string, error) {
	var title string
	err := db.pool.QueryRow(ctx, `SELECT title FROM change_sets WHERE id = $1`, id).Scan(&title)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("store: change set title: %w", err)
	}
	return title, nil
}

// GetChangeSet returns a change set the viewer can see, or ErrNotFound.
func (db *DB) GetChangeSet(ctx context.Context, v Viewer, id string) (ChangeSet, error) {
	q := newVisibility(v, id)
	c, err := scanChangeSet(db.pool.QueryRow(ctx, `SELECT `+changeSetColumns+` FROM change_sets cs WHERE cs.id = $1 AND `+q.changeSet("cs"), q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return ChangeSet{}, ErrNotFound
	}
	if err != nil {
		return ChangeSet{}, fmt.Errorf("store: get change set: %w", err)
	}
	return c, nil
}

// ChangeSetCursor is the position after which ListChangeSets continues.
type ChangeSetCursor struct {
	CreatedAt time.Time
	ID        string
}

// ListChangeSets returns up to limit change sets the viewer can see,
// newest first, optionally only those with a status.
func (db *DB) ListChangeSets(ctx context.Context, v Viewer, status string, after *ChangeSetCursor, limit int) ([]ChangeSet, error) {
	q := newVisibility(v)
	where := q.changeSet("cs")
	if status != "" {
		where += ` AND cs.status = ` + q.arg(status)
	}
	if after != nil {
		where += ` AND (cs.created_at, cs.id) < (` + q.arg(after.CreatedAt) + `, ` + q.arg(after.ID) + `::uuid)`
	}
	rows, err := db.pool.Query(ctx, `SELECT `+changeSetColumns+` FROM change_sets cs WHERE `+where+
		` ORDER BY cs.created_at DESC, cs.id DESC LIMIT `+q.arg(limit), q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list change sets: %w", err)
	}
	sets, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ChangeSet, error) { return scanChangeSet(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list change sets: %w", err)
	}
	return sets, nil
}

// LockChangeSet returns a change set the viewer can see and locks it until
// the transaction ends, or ErrNotFound.
func (tx *Tx) LockChangeSet(ctx context.Context, v Viewer, id string) (ChangeSet, error) {
	q := newVisibility(v, id)
	c, err := scanChangeSet(tx.tx.QueryRow(ctx, `SELECT `+changeSetColumns+` FROM change_sets cs WHERE cs.id = $1 AND `+q.changeSet("cs")+` FOR UPDATE OF cs`, q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return ChangeSet{}, ErrNotFound
	}
	if err != nil {
		return ChangeSet{}, fmt.Errorf("store: lock change set: %w", err)
	}
	return c, nil
}

// UpdateChangeSet stores a change set's title, rationale, steps, aliases,
// source and status, and bumps its version.
func (tx *Tx) UpdateChangeSet(ctx context.Context, c ChangeSet, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE change_sets SET title = $2, rationale_md = $3, steps = $4, aliases = $5, source = $6, status = $7,
			updated_at = $8, version = version + 1
		WHERE id = $1 RETURNING version`,
		c.ID, c.Title, c.RationaleMD, []byte(c.Steps), []byte(c.Aliases), nullJSON(c.Source), c.Status, at).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("store: update change set: %w", err)
	}
	return version, nil
}

// MarkChangeSetApplied records that a change set was applied, by whom,
// with which resulting configuration version, the steps that undo it and
// what each step did, and bumps its version.
func (tx *Tx) MarkChangeSetApplied(ctx context.Context, id, by string, configVersion int64, inverse, applied json.RawMessage, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE change_sets SET status = 'applied', applied_by_actor_id = $2, applied_at = $3,
			applied_config_version = $4, inverse_steps = $5, applied_steps = $6, updated_at = $3, version = version + 1
		WHERE id = $1 RETURNING version`, id, by, at, configVersion, []byte(inverse), []byte(applied)).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("store: mark change set applied: %w", err)
	}
	return version, nil
}
