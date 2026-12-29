package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

const eventColumns = `e.seq, e.id::text, e.type, e.schema_version,
	e.actor_id::text, (SELECT a.kind FROM actors a WHERE a.id = e.actor_id),
	e.on_behalf_of_actor_id::text, (SELECT a.kind FROM actors a WHERE a.id = e.on_behalf_of_actor_id),
	e.subject_kind, e.subject_id::text, coalesce(e.subject_project_id::text, ''),
	e.mutation_name, e.client_mutation_id::text, e.payload, coalesce(e.visibility_scope, ''), e.occurred_at,
	CASE WHEN e.subject_kind IN ('comment', 'attachment') THEN coalesce((SELECT coalesce(c.payload->'comment', c.payload->'attachment')->>'item_id'
		FROM events c WHERE c.subject_kind = e.subject_kind AND c.subject_id = e.subject_id AND c.type IN ('comment.created', 'attachment.added') LIMIT 1), '')
	ELSE '' END, coalesce(e.import_id::text, ''), coalesce(e.automation_id::text, ''), e.erased_at`

func scanEvent(row pgx.CollectableRow) (Event, error) {
	var r eventRow
	err := row.Scan(r.targets()...)
	return r.event(), err
}

// eventRow holds the scan targets of eventColumns.
type eventRow struct {
	e                              Event
	mutationName, clientMutationID *string
	payload                        []byte
}

func (r *eventRow) targets() []any {
	e := &r.e
	return []any{&e.Seq, &e.ID, &e.Type, &e.SchemaVersion,
		&e.ActorID, &e.ActorKind, &e.OnBehalfOfID, &e.OnBehalfKind,
		&e.Subject.Kind, &e.Subject.ID, &e.Subject.ProjectID,
		&r.mutationName, &r.clientMutationID, &r.payload, &e.Visibility, &e.OccurredAt, &e.SubjectItemID, &e.ImportID, &e.AutomationID, &e.ErasedAt}
}

func (r *eventRow) event() Event {
	e := r.e
	if r.mutationName != nil && r.clientMutationID != nil {
		e.Mutation = &MutationRef{Name: *r.mutationName, ClientMutationID: *r.clientMutationID}
	}
	e.Payload = r.payload
	return e
}

// ItemTimeline returns up to limit events about an item the viewer can
// see, newest first, with seq below before (0 for the newest). Events
// about an item are those with the item as subject, those about its
// comments, attachments and proposals, and link events from or to it; a
// link event is included only when the viewer can also see the other
// item. Each event must also be one the viewer may receive in the event
// feed (eventVisible), so the same scopes and explicit-access rules apply.
// It returns ErrNotFound when the viewer can't see the item.
func (db *DB) ItemTimeline(ctx context.Context, v Viewer, itemID string, before int64, limit int) ([]Event, error) {
	if _, err := db.GetItem(ctx, v, itemID); err != nil {
		return nil, err
	}
	q := newVisibility(v, itemID)
	other := func(id string) string {
		return `EXISTS (SELECT 1 FROM items o JOIN projects op ON op.id = o.project_id WHERE o.id = ` + id + ` AND ` + q.item("o", "op") + `)`
	}
	where := `(
		(e.subject_kind = 'item' AND e.subject_id = $1 AND (e.type NOT IN ('item.link_added', 'item.link_removed') OR ` + other("(e.payload->>'to_item_id')::uuid") + `))
		OR (e.type IN ('item.link_added', 'item.link_removed') AND e.payload->>'to_item_id' = $1::text AND ` + other("e.subject_id") + `)
		OR (e.subject_kind IN ('comment', 'attachment') AND e.subject_id IN (
			SELECT c.subject_id FROM events c WHERE c.type IN ('comment.created', 'attachment.added')
				AND coalesce(c.payload->'comment', c.payload->'attachment')->>'item_id' = $1::text))
		OR (e.subject_kind = 'proposal' AND e.subject_id IN (SELECT pr.id FROM proposals pr WHERE pr.item_id = $1))
	)`
	where += ` AND ` + q.eventVisible("e")
	if before > 0 {
		where += ` AND e.seq < ` + q.arg(before)
	}
	rows, err := db.pool.Query(ctx, `SELECT `+eventColumns+` FROM events e WHERE `+where+` ORDER BY e.seq DESC LIMIT `+q.arg(limit), q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: item timeline: %w", err)
	}
	events, err := pgx.CollectRows(rows, scanEvent)
	if err != nil {
		return nil, fmt.Errorf("store: item timeline: %w", err)
	}
	return events, nil
}

// ProposalCursor is the position after which ListProposals continues.
type ProposalCursor struct {
	CreatedAt time.Time
	ID        string
}

// ProposalFilter narrows ListProposals. Empty fields don't filter.
type ProposalFilter struct {
	Status     string
	ItemID     string
	ProposerID string
}

// ListProposals returns up to limit proposals the viewer can see, newest
// first.
func (db *DB) ListProposals(ctx context.Context, v Viewer, f ProposalFilter, after *ProposalCursor, limit int) ([]Proposal, error) {
	q := newVisibility(v)
	where := q.proposal("pr")
	if f.Status != "" {
		where += ` AND pr.status = ` + q.arg(f.Status)
	}
	if f.ItemID != "" {
		where += ` AND pr.item_id = ` + q.arg(f.ItemID) + `::uuid`
	}
	if f.ProposerID != "" {
		where += ` AND pr.proposer_actor_id = ` + q.arg(f.ProposerID) + `::uuid`
	}
	if after != nil {
		where += ` AND (pr.created_at, pr.id) < (` + q.arg(after.CreatedAt) + `, ` + q.arg(after.ID) + `::uuid)`
	}
	rows, err := db.pool.Query(ctx, `SELECT `+proposalColumns+` FROM proposals pr WHERE `+where+
		` ORDER BY pr.created_at DESC, pr.id DESC LIMIT `+q.arg(limit), q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list proposals: %w", err)
	}
	proposals, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Proposal, error) { return scanProposal(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list proposals: %w", err)
	}
	return proposals, nil
}

// ErrProjectNotFound is returned when a filter names a project the viewer
// can't see.
var ErrProjectNotFound = errors.New("store: project not found")

// ActorActivity returns up to limit events the actor made (as the event's
// actor, not on someone's behalf), newest first, with seq below before (0
// for the newest). projectID, when set, keeps only events about that
// project and what is in it. Each event must be one the viewer may
// receive in the event feed (eventVisible), so events about items the
// viewer can't see, or that were deleted, are left out. It returns
// ErrNotFound when the viewer can't see the actor, disabled actors
// included, and ErrProjectNotFound when it can't see the project.
func (db *DB) ActorActivity(ctx context.Context, v Viewer, actorID, projectID string, before int64, limit int) ([]Event, error) {
	q := newVisibility(v, actorID)
	var ok bool
	if err := db.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM actors a WHERE a.id = $1 AND `+q.actor("a")+`)`, q.args...).Scan(&ok); err != nil {
		return nil, fmt.Errorf("store: actor activity: %w", err)
	}
	if !ok {
		return nil, ErrNotFound
	}
	if projectID != "" {
		p := newVisibility(v, projectID)
		if err := db.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM projects p WHERE p.id = $1 AND `+p.project("p")+`)`, p.args...).Scan(&ok); err != nil {
			return nil, fmt.Errorf("store: actor activity: %w", err)
		}
		if !ok {
			return nil, ErrProjectNotFound
		}
	}
	q = newVisibility(v, actorID)
	where := `e.actor_id = $1::uuid`
	if projectID != "" {
		where += ` AND e.subject_project_id = ` + q.arg(projectID) + `::uuid`
	}
	if before > 0 {
		where += ` AND e.seq < ` + q.arg(before)
	}
	where += ` AND ` + q.eventVisible("e")
	rows, err := db.pool.Query(ctx, `SELECT `+eventColumns+` FROM events e WHERE `+where+` ORDER BY e.seq DESC LIMIT `+q.arg(limit), q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: actor activity: %w", err)
	}
	events, err := pgx.CollectRows(rows, scanEvent)
	if err != nil {
		return nil, fmt.Errorf("store: actor activity: %w", err)
	}
	return events, nil
}
