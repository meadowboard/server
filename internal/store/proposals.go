package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Proposal is a mutation held for human review.
type Proposal struct {
	ID              string
	ProjectID       string
	ItemID          string // empty for a proposed createItem
	ProposerID      string
	OnBehalfOfID    string
	MutationName    string
	MutationVersion int
	MutationArgs    json.RawMessage
	BaseItemVersion *int64
	Evidence        json.RawMessage // nil when none was given
	RationaleMD     *string
	Status          string // open, approved, rejected, superseded or conflict
	ReviewedBy      string
	ReviewedAt      *time.Time
	ReviewNoteMD    *string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	Version         int64
}

const proposalColumns = `pr.id::text, pr.project_id::text, coalesce(pr.item_id::text, ''), pr.proposer_actor_id::text, pr.on_behalf_of_actor_id::text,
	pr.mutation_name, pr.mutation_version, pr.mutation_args, pr.base_item_version, nullif(pr.evidence, '{}'::jsonb), pr.rationale_md,
	pr.status, coalesce(pr.reviewed_by::text, ''), pr.reviewed_at, pr.review_note_md, pr.created_at, pr.updated_at, pr.version`

func scanProposal(row pgx.Row) (Proposal, error) {
	var p Proposal
	err := row.Scan(&p.ID, &p.ProjectID, &p.ItemID, &p.ProposerID, &p.OnBehalfOfID, &p.MutationName, &p.MutationVersion, &p.MutationArgs,
		&p.BaseItemVersion, &p.Evidence, &p.RationaleMD, &p.Status, &p.ReviewedBy, &p.ReviewedAt, &p.ReviewNoteMD, &p.CreatedAt, &p.UpdatedAt, &p.Version)
	return p, err
}

// proposalVisible returns the predicate for proposals the viewer can see:
// those about an item it can see, or, for a proposed new item, in a
// project it can see.
func (q *visibility) proposal(pr string) string {
	return `(CASE WHEN ` + pr + `.item_id IS NULL
		THEN EXISTS (SELECT 1 FROM projects p WHERE p.id = ` + pr + `.project_id AND ` + q.project("p") + `)
		ELSE EXISTS (SELECT 1 FROM items i JOIN projects p ON p.id = i.project_id WHERE i.id = ` + pr + `.item_id AND ` + q.item("i", "p") + `)
		END)`
}

// InsertProposal stores a new open proposal.
func (tx *Tx) InsertProposal(ctx context.Context, p Proposal) error {
	evidence := p.Evidence
	if len(evidence) == 0 {
		evidence = json.RawMessage(`{}`)
	}
	_, err := tx.tx.Exec(ctx, `INSERT INTO proposals (id, project_id, item_id, proposer_actor_id, on_behalf_of_actor_id, mutation_name,
			mutation_version, mutation_args, base_item_version, evidence, rationale_md, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'open', $12, $12)`,
		p.ID, p.ProjectID, nullIfEmpty(p.ItemID), p.ProposerID, p.OnBehalfOfID, p.MutationName, p.MutationVersion,
		[]byte(p.MutationArgs), p.BaseItemVersion, []byte(evidence), p.RationaleMD, p.CreatedAt)
	if err != nil {
		return fmt.Errorf("store: insert proposal: %w", err)
	}
	return nil
}

// LockProposal returns a proposal the viewer can see and locks it until
// the transaction ends, or ErrNotFound.
func (tx *Tx) LockProposal(ctx context.Context, v Viewer, id string) (Proposal, error) {
	q := newVisibility(v, id)
	p, err := scanProposal(tx.tx.QueryRow(ctx, `SELECT `+proposalColumns+` FROM proposals pr WHERE pr.id = $1 AND `+q.proposal("pr")+` FOR UPDATE OF pr`, q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Proposal{}, ErrNotFound
	}
	if err != nil {
		return Proposal{}, fmt.Errorf("store: lock proposal: %w", err)
	}
	return p, nil
}

// LockOpenProposalsOn locks the open proposals one proposer made, acting
// for onBehalfOf, on an item, oldest first.
func (tx *Tx) LockOpenProposalsOn(ctx context.Context, itemID, proposerID, onBehalfOf string) ([]Proposal, error) {
	rows, err := tx.tx.Query(ctx, `SELECT `+proposalColumns+` FROM proposals pr
		WHERE pr.item_id = $1 AND pr.proposer_actor_id = $2 AND pr.on_behalf_of_actor_id = $3 AND pr.status = 'open'
		ORDER BY pr.created_at, pr.id FOR UPDATE OF pr`, itemID, proposerID, onBehalfOf)
	if err != nil {
		return nil, fmt.Errorf("store: open proposals: %w", err)
	}
	ps, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Proposal, error) { return scanProposal(r) })
	if err != nil {
		return nil, fmt.Errorf("store: open proposals: %w", err)
	}
	return ps, nil
}

// CloseProposal records the review outcome of a proposal: approved or
// rejected with a reviewer, or conflict without one.
func (tx *Tx) CloseProposal(ctx context.Context, id, status, reviewer string, note *string, at time.Time) error {
	var reviewedBy, reviewedAt any
	if status == "approved" || status == "rejected" {
		reviewedBy, reviewedAt = reviewer, at
	}
	_, err := tx.tx.Exec(ctx, `UPDATE proposals SET status = $2, reviewed_by = $3, reviewed_at = $4, review_note_md = $5,
		updated_at = $6, version = version + 1 WHERE id = $1`, id, status, reviewedBy, reviewedAt, note, at)
	if err != nil {
		return fmt.Errorf("store: close proposal: %w", err)
	}
	return nil
}

// ReopenProposal sets a decided proposal back to open and clears its
// review.
func (tx *Tx) ReopenProposal(ctx context.Context, id string, at time.Time) error {
	return tx.CloseProposal(ctx, id, "open", "", nil, at)
}

// GetProposal returns a proposal the viewer can see, or ErrNotFound.
func (db *DB) GetProposal(ctx context.Context, v Viewer, id string) (Proposal, error) {
	q := newVisibility(v, id)
	p, err := scanProposal(db.pool.QueryRow(ctx, `SELECT `+proposalColumns+` FROM proposals pr WHERE pr.id = $1 AND `+q.proposal("pr"), q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Proposal{}, ErrNotFound
	}
	if err != nil {
		return Proposal{}, fmt.Errorf("store: get proposal: %w", err)
	}
	return p, nil
}

// ItemOfEntity returns the item a comment or attachment belongs to, and
// whether it exists. table is comments or attachments.
func (tx *Tx) ItemOfEntity(ctx context.Context, table, id string) (string, bool, error) {
	if table != "comments" && table != "attachments" {
		return "", false, fmt.Errorf("store: ItemOfEntity: unknown table %q", table)
	}
	var itemID string
	err := tx.tx.QueryRow(ctx, `SELECT item_id::text FROM `+table+` WHERE id = $1`, id).Scan(&itemID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("store: item of %s: %w", table, err)
	}
	return itemID, true, nil
}

// GrantedScopes returns the scopes granted to an agent or app, or
// ErrNotFound for any other actor.
func (db *DB) GrantedScopes(ctx context.Context, actorID string) ([]string, error) {
	var scopes []string
	err := db.pool.QueryRow(ctx, `SELECT granted_scopes FROM agents WHERE actor_id = $1
		UNION ALL SELECT granted_scopes FROM apps WHERE actor_id = $1 AND uninstalled_at IS NULL`, actorID).Scan(&scopes)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: granted scopes: %w", err)
	}
	return scopes, nil
}
