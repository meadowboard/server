package mutate

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type proposalPayload struct {
	Proposal wire.Proposal `json:"proposal"`
}

type proposalReviewedPayload struct {
	ReviewedBy string  `json:"reviewed_by_actor_id"`
	NoteMD     *string `json:"note_md,omitempty"`
	ReasonMD   *string `json:"reason_md,omitempty"`
}

type proposalConflictPayload struct {
	Current map[string]any `json:"current"`
}

func proposalSubject(p store.Proposal) store.Subject {
	return store.Subject{Kind: "proposal", ID: p.ID, ProjectID: p.ProjectID}
}

// proposalTarget resolves the item a proposed mutation changes, or for
// createItem the project it creates the item in, as seen by the caller.
func proposalTarget(ctx context.Context, m *Mutation, name string, args json.RawMessage) (projectID, itemID string, err error) {
	var a struct {
		ProjectID    string `json:"project_id"`
		ItemID       string `json:"item_id"`
		FromItemID   string `json:"from_item_id"`
		CommentID    string `json:"comment_id"`
		AttachmentID string `json:"attachment_id"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return "", "", err
	}
	if name == "createItem" {
		p, err := lockOpenProject(ctx, m, a.ProjectID)
		return p.ID, "", err
	}
	kind := "item"
	switch {
	case a.ItemID != "":
		itemID = a.ItemID
	case a.FromItemID != "":
		itemID = a.FromItemID
	case a.CommentID != "":
		kind = "comment"
		itemID, err = itemOf(ctx, m, "comments", a.CommentID)
	case a.AttachmentID != "":
		kind = "attachment"
		itemID, err = itemOf(ctx, m, "attachments", a.AttachmentID)
	}
	if err != nil {
		return "", "", err
	}
	it, err := lockItem(ctx, m, itemID)
	var r *Rejection
	if errors.As(err, &r) && r.ReasonKey == "item.not_found" {
		return "", "", NotFound(kind) // a comment or attachment is visible exactly when its item is
	}
	if err != nil {
		return "", "", err
	}
	return it.ProjectID, it.ID, nil
}

func itemOf(ctx context.Context, m *Mutation, table, id string) (string, error) {
	itemID, ok, err := m.Tx.ItemOfEntity(ctx, table, id)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", NotFound(table[:len(table)-1])
	}
	return itemID, nil
}

// propose stores a mutation as an open proposal by the caller and emits
// proposal.created.
func propose(ctx context.Context, m *Mutation, id string, pm wire.ProposedMutation, rationale *string) error {
	projectID, itemID, err := proposalTarget(ctx, m, pm.Name, pm.Args)
	if err != nil {
		return err
	}
	principal := m.Caller.Viewer.PrincipalID
	if principal == "" {
		principal = m.Caller.Actor.ID
	}
	p := store.Proposal{
		ID: id, ProjectID: projectID, ItemID: itemID, ProposerID: m.Caller.Actor.ID, OnBehalfOfID: principal,
		MutationName: pm.Name, MutationVersion: pm.Version, MutationArgs: pm.Args, Evidence: m.evidence,
		RationaleMD: rationale, Status: "open", CreatedAt: m.Now, UpdatedAt: m.Now, Version: 1,
	}
	if pm.Base != nil {
		p.BaseItemVersion = pm.Base.ItemVersion
	}
	if err := m.Tx.InsertProposal(ctx, p); err != nil {
		return err
	}
	m.proposalID = id
	if err := m.emit(ctx, "proposal.created", proposalSubject(p), proposalPayload{Proposal: wire.FromProposal(p)}); err != nil {
		return err
	}
	return supersede(ctx, m, p)
}

// supersede closes the proposer's older open proposals on the same item
// that p replaces (specs/mutations/createProposal.md, Superseding).
func supersede(ctx context.Context, m *Mutation, p store.Proposal) error {
	if p.ItemID == "" {
		return nil
	}
	open, err := m.Tx.LockOpenProposalsOn(ctx, p.ItemID, p.ProposerID, p.OnBehalfOfID)
	if err != nil {
		return err
	}
	newer := domain.ProposedChange{Name: p.MutationName, Args: p.MutationArgs}
	for _, old := range open {
		if old.ID == p.ID || !domain.Supersedes(newer, domain.ProposedChange{Name: old.MutationName, Args: old.MutationArgs}) {
			continue
		}
		if err := m.Tx.CloseProposal(ctx, old.ID, "superseded", "", nil, m.Now); err != nil {
			return err
		}
		if err := m.emit(ctx, "proposal.superseded", proposalSubject(old), proposalSupersededPayload{SupersededBy: &p.ID}); err != nil {
			return err
		}
	}
	return nil
}

// autoPropose turns a submitted mutation into a proposal, for callers that
// may only propose it (specs/mutations/README.md#autonomy).
func autoPropose(ctx context.Context, m *Mutation) error {
	pm := wire.ProposedMutation{Name: m.Request.Name, Version: m.Request.Version, Args: m.Request.Args}
	if m.Request.Base != nil {
		pm.Base = &wire.MutationBase{ItemVersion: m.Request.Base.ItemVersion}
	}
	return propose(ctx, m, m.NewID(), pm, nil)
}

type createProposalArgs struct {
	ProposalID  string                `json:"proposal_id"`
	Mutation    wire.ProposedMutation `json:"mutation"`
	RationaleMD *string               `json:"rationale_md"`
}

// createProposal implements specs/mutations/createProposal.md.
func createProposal(ctx context.Context, m *Mutation) error {
	var a createProposalArgs
	if err := m.DecodeArgs(&a); err != nil {
		return err
	}
	if _, err := proposedSpec(m, a.Mutation.Name, a.Mutation.Version); err != nil {
		return err
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "proposals", a.ProposalID); err != nil {
		return err
	} else if taken {
		return Reject(http.StatusBadRequest, "mutation.id_conflict")
	}
	return propose(ctx, m, a.ProposalID, a.Mutation, normalizedMarkdown(a.RationaleMD))
}

// proposedSpec returns the spec of a mutation held in a proposal, after
// checking that it can be proposed and validating its args.
func proposedSpec(m *Mutation, name string, version int) (*spec.Mutation, error) {
	s, ok := m.exec.Catalog.Lookup(name)
	if !ok || !s.Proposable {
		return nil, m.Reject("mutation.unknown")
	}
	if !s.SupportsVersion(version) {
		return nil, Reject(http.StatusBadRequest, "mutation.version_unsupported")
	}
	if _, ok := m.exec.Handlers[name]; !ok {
		return nil, Reject(http.StatusNotImplemented, "mutation.not_implemented")
	}
	var args struct {
		Mutation struct {
			Args json.RawMessage `json:"args"`
		} `json:"mutation"`
	}
	if err := m.DecodeArgs(&args); err != nil {
		return nil, err
	}
	var argsErr *spec.ArgsError
	if err := s.ValidateArgs(args.Mutation.Args); errors.As(err, &argsErr) {
		return nil, InvalidArg("/mutation/args" + argsErr.Field)
	} else if err != nil {
		return nil, InvalidArg("/mutation/args")
	}
	return s, nil
}

func normalizedMarkdown(s *string) *string {
	if s == nil {
		return nil
	}
	n := domain.NormalizeMarkdown(*s)
	return &n
}

// lockOpenProposal locks an open proposal the caller can see, for review.
func lockOpenProposal(ctx context.Context, m *Mutation, id string) (store.Proposal, error) {
	if m.Caller.Actor.Kind != "human" {
		return store.Proposal{}, m.Reject("proposal.reviewer_not_human")
	}
	if m.Caller.Viewer.Role == "guest" {
		return store.Proposal{}, Reject(http.StatusForbidden, "permission.denied")
	}
	p, err := m.Tx.LockProposal(ctx, m.Caller.Viewer, id)
	if errors.Is(err, store.ErrNotFound) {
		return p, m.Reject("proposal.not_found")
	}
	if err != nil {
		return p, err
	}
	if p.Status != "open" {
		return p, m.Reject("proposal.not_open")
	}
	return p, nil
}

// proposerCaller returns the caller a proposal's mutation is applied as:
// the proposer, acting for the principal it proposed on behalf of, with
// that principal's current role and the proposer's current scopes.
func proposerCaller(ctx context.Context, m *Mutation, p store.Proposal) (Caller, error) {
	denied := m.Reject("proposal.proposer_not_allowed")
	actor, err := m.DB.GetActor(ctx, p.ProposerID)
	if err != nil {
		return Caller{}, err
	}
	principal, err := m.DB.GetActor(ctx, p.OnBehalfOfID)
	if err != nil {
		return Caller{}, err
	}
	if actor.Status != "active" || principal.Status != "active" {
		return Caller{}, denied
	}
	role := "member" // agents and apps acting for themselves
	if principal.Kind == "human" {
		if role, err = m.RoleOf(ctx, principal); errors.Is(err, store.ErrNotFound) {
			return Caller{}, denied
		} else if err != nil {
			return Caller{}, err
		}
	}
	v := store.Viewer{ActorID: actor.ID, PrincipalID: principal.ID, Role: role, AllScopes: actor.Kind == "human", Now: m.Now}
	if actor.Kind != "human" {
		if v.Scopes, err = m.DB.GrantedScopes(ctx, actor.ID); err != nil {
			return Caller{}, err
		}
	}
	return Caller{Actor: actor, Viewer: v}, nil
}

type approveProposalArgs struct {
	ProposalID string          `json:"proposal_id"`
	NoteMD     *string         `json:"note_md"`
	Args       json.RawMessage `json:"args"`
}

// approveProposal implements specs/mutations/approveProposal.md. The
// proposed mutation runs in the same transaction, as the proposer, with
// its events referring to the approval.
func approveProposal(ctx context.Context, m *Mutation) error {
	var a approveProposalArgs
	if err := m.DecodeArgs(&a); err != nil {
		return err
	}
	p, err := lockOpenProposal(ctx, m, a.ProposalID)
	if err != nil {
		return err
	}
	if p.ProposerID == m.Caller.Actor.ID || p.OnBehalfOfID == m.Caller.Actor.ID {
		return m.Reject("proposal.self_review")
	}
	s, ok := m.exec.Catalog.Lookup(p.MutationName)
	handler, implemented := m.exec.Handlers[p.MutationName]
	if !ok || !s.SupportsVersion(p.MutationVersion) || !implemented {
		return Reject(http.StatusNotImplemented, "mutation.not_implemented")
	}
	proposer, err := proposerCaller(ctx, m, p)
	if err != nil {
		return err
	}
	for _, scope := range s.Scopes {
		if !proposer.Has(scope) && (!proposableWrite(scope) || !proposer.Has("items:propose")) {
			return m.Reject("proposal.proposer_not_allowed")
		}
	}
	args, edited, err := editedArgs(ctx, m, p, s, a.Args)
	if err != nil {
		return err
	}

	note := normalizedMarkdown(a.NoteMD)
	if err := m.Tx.CloseProposal(ctx, p.ID, "approved", m.Caller.Actor.ID, note, m.Now); err != nil {
		return err
	}
	if err := m.Emit(ctx, "proposal.approved", proposalSubject(p), proposalApprovedPayload{ReviewedBy: m.Caller.Actor.ID, NoteMD: note, EditedArgs: edited}); err != nil {
		return err
	}

	nested := &Mutation{
		Tx: m.Tx, DB: m.DB, RoleOf: m.RoleOf, Caller: proposer, Spec: s, Now: m.Now, ids: m.ids, exec: m.exec,
		evidence: p.Evidence,
		Request: Request{
			ClientMutationID: m.Request.ClientMutationID, Name: p.MutationName, Version: p.MutationVersion,
			Args: args, Evidence: p.Evidence,
		},
		ref: &store.MutationRef{Name: m.Request.Name, ClientMutationID: m.Request.ClientMutationID},
	}
	if p.BaseItemVersion != nil {
		nested.Request.Base = &Base{ItemVersion: p.BaseItemVersion}
	}
	err = handler(ctx, nested)
	var conflict *Conflict
	if errors.As(err, &conflict) {
		// Everything above is rolled back; the conflict is recorded on the
		// proposal in the transaction that stores the result.
		conflict.then = func(ctx context.Context, m *Mutation) error {
			if err := m.Tx.CloseProposal(ctx, p.ID, "conflict", "", nil, m.Now); err != nil {
				return err
			}
			return m.emit(ctx, "proposal.conflict", proposalSubject(p), proposalConflictPayload{Current: conflict.Current})
		}
		return conflict
	}
	var r *Rejection
	if errors.As(err, &r) && r.HTTPStatus == http.StatusForbidden {
		// The reviewer may do this; the proposer no longer may.
		return m.Reject("proposal.proposer_not_allowed")
	}
	if err != nil {
		return err
	}
	m.lastSeq = max(m.lastSeq, nested.lastSeq)
	return nil
}

type proposalApprovedPayload struct {
	ReviewedBy string          `json:"reviewed_by_actor_id"`
	NoteMD     *string         `json:"note_md,omitempty"`
	EditedArgs json.RawMessage `json:"edited_args,omitempty"`
}

// editedArgs returns the args to apply for an approval: the reviewer's
// edit when there is one (also returned as edited), else the proposed
// args. An edit is validated like the proposed args were, and must name
// the same project and item as the proposal.
func editedArgs(ctx context.Context, m *Mutation, p store.Proposal, s *spec.Mutation, edit json.RawMessage) (args, edited json.RawMessage, err error) {
	if len(edit) == 0 || string(edit) == "null" {
		return p.MutationArgs, nil, nil
	}
	var argsErr *spec.ArgsError
	if err := s.ValidateArgs(edit); errors.As(err, &argsErr) {
		return nil, nil, InvalidArg("/args" + argsErr.Field)
	} else if err != nil {
		return nil, nil, InvalidArg("/args")
	}
	projectID, itemID, err := proposalTarget(ctx, m, p.MutationName, edit)
	if err != nil {
		return nil, nil, err
	}
	if projectID != p.ProjectID || itemID != p.ItemID {
		return nil, nil, m.Reject("proposal.edit_target_changed")
	}
	return edit, edit, nil
}

type rejectProposalArgs struct {
	ProposalID string  `json:"proposal_id"`
	ReasonMD   *string `json:"reason_md"`
}

// rejectProposal implements specs/mutations/rejectProposal.md.
func rejectProposal(ctx context.Context, m *Mutation) error {
	var a rejectProposalArgs
	if err := m.DecodeArgs(&a); err != nil {
		return err
	}
	p, err := lockOpenProposal(ctx, m, a.ProposalID)
	if err != nil {
		return err
	}
	reason := normalizedMarkdown(a.ReasonMD)
	if err := m.Tx.CloseProposal(ctx, p.ID, "rejected", m.Caller.Actor.ID, reason, m.Now); err != nil {
		return err
	}
	return m.Emit(ctx, "proposal.rejected", proposalSubject(p), proposalReviewedPayload{ReviewedBy: m.Caller.Actor.ID, ReasonMD: reason})
}

type reopenProposalArgs struct {
	ProposalID string `json:"proposal_id"`
}

type proposalReopenedPayload struct {
	ReopenedBy string `json:"reopened_by_actor_id"`
}

// reopenProposal implements specs/mutations/reopenProposal.md: the person
// who rejected a proposal takes the rejection back, and it waits for review
// again.
func reopenProposal(ctx context.Context, m *Mutation) error {
	var a reopenProposalArgs
	if err := m.DecodeArgs(&a); err != nil {
		return err
	}
	if m.Caller.Actor.Kind != "human" {
		return m.Reject("proposal.reviewer_not_human")
	}
	p, err := m.Tx.LockProposal(ctx, m.Caller.Viewer, a.ProposalID)
	if errors.Is(err, store.ErrNotFound) {
		return m.Reject("proposal.not_found")
	}
	if err != nil {
		return err
	}
	if p.Status != "rejected" {
		return m.Reject("proposal.not_rejected")
	}
	if p.ReviewedBy != m.Caller.Actor.ID {
		return m.Reject("proposal.not_reviewer")
	}
	if p.ItemID != "" {
		// The proposer has another version of this change waiting for
		// review; reopening would put both in front of the reviewer.
		open, err := m.Tx.LockOpenProposalsOn(ctx, p.ItemID, p.ProposerID, p.OnBehalfOfID)
		if err != nil {
			return err
		}
		for _, o := range open {
			if o.MutationName == p.MutationName && o.ID != p.ID {
				return m.Reject("proposal.replaced")
			}
		}
	}
	if err := m.Tx.ReopenProposal(ctx, p.ID, m.Now); err != nil {
		return err
	}
	return m.Emit(ctx, "proposal.reopened", proposalSubject(p), proposalReopenedPayload{ReopenedBy: m.Caller.Actor.ID})
}

// proposableWrite reports whether items:propose stands in for scope when a
// proposal is approved: the write scopes of the mutations that can be
// proposed. Other scopes, such as confidential:read, the proposer needs
// itself.
func proposableWrite(scope string) bool {
	return scope == "items:write" || scope == "comments:write" || scope == "attachments:write"
}
