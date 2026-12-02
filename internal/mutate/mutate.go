// Package mutate executes named mutations: the only write path for
// workspace content (specs/mutations/README.md). It checks the request
// against the spec, decides between applying and proposing, runs the
// mutation's handler in one transaction with its events, and stores the
// result so that resending a mutation returns the original result.
package mutate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
)

// Request is a submitted mutation (the MutationEnvelope schema).
type Request struct {
	ClientMutationID string          `json:"client_mutation_id"`
	Name             string          `json:"name"`
	Version          int             `json:"version"`
	Args             json.RawMessage `json:"args"`
	Base             *Base           `json:"base,omitempty"`
	Evidence         json.RawMessage `json:"evidence,omitempty"`
	IssuedAt         *time.Time      `json:"issued_at,omitempty"`
}

// Base is what the client based the mutation on.
type Base struct {
	ItemVersion *int64 `json:"item_version,omitempty"`
}

// Caller is who submits a mutation.
type Caller struct {
	Actor  store.Actor
	Viewer store.Viewer
}

// Has reports whether the caller was granted scope.
func (c Caller) Has(scope string) bool {
	return c.Viewer.AllScopes || slices.Contains(c.Viewer.Scopes, scope)
}

// Result is the outcome of a mutation. Rejections carry ReasonKey, Detail
// and the HTTP status they are answered with.
type Result struct {
	Status     string // applied, proposed, conflict or rejected
	Seq        int64
	ProposalID string
	ReasonKey  string
	Detail     string
	HTTPStatus int
	Current    json.RawMessage
}

// Rejection is returned by handlers to reject a mutation. Nothing the
// handler wrote is kept.
type Rejection struct {
	HTTPStatus int
	ReasonKey  string
	Detail     string // for mutation.args_invalid: a JSON pointer into args
}

func (r *Rejection) Error() string { return "mutate: rejected: " + r.ReasonKey }

// Reject returns a rejection.
func Reject(status int, reasonKey string) *Rejection {
	return &Rejection{HTTPStatus: status, ReasonKey: reasonKey}
}

// InvalidArg rejects with mutation.args_invalid for the field at pointer.
func InvalidArg(pointer string) *Rejection {
	return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.args_invalid", Detail: pointer}
}

// NotFound rejects because an entity of kind does not exist or the caller
// may not see it.
func NotFound(kind string) *Rejection {
	return Reject(http.StatusNotFound, kind+".not_found")
}

// Handler applies one mutation inside m's transaction.
type Handler func(ctx context.Context, m *Mutation) error

// Mutation is a mutation being applied.
type Mutation struct {
	Tx       *store.Tx
	DB       *store.DB
	RoleOf   func(ctx context.Context, a store.Actor) (string, error)
	Caller   Caller
	Request  Request
	Spec     *spec.Mutation
	Now      time.Time
	ids      domain.IDGenerator
	lastSeq  int64
	evidence json.RawMessage
}

// Reject rejects the mutation with one of its own reasons, answered with
// the HTTP status the spec declares for it.
func (m *Mutation) Reject(reasonKey string) error {
	status, ok := m.Spec.Reasons[reasonKey]
	if !ok {
		return fmt.Errorf("mutate: %s has no reason %s in the spec", m.Request.Name, reasonKey)
	}
	return Reject(status, reasonKey)
}

// Conflict ends the mutation with a conflict result carrying the current
// values of the conflicting fields. Nothing is changed.
type Conflict struct {
	Current map[string]any
}

func (c *Conflict) Error() string { return "mutate: conflict" }

// NewID returns a new server-generated UUIDv7.
func (m *Mutation) NewID() string { return m.ids.NewID().String() }

// DecodeArgs decodes the (already validated) args into v.
func (m *Mutation) DecodeArgs(v any) error {
	return json.Unmarshal(m.Request.Args, v)
}

// Emit appends an event caused by this mutation. It fills in the id,
// schema version, actor, on-behalf-of actor, mutation reference, evidence
// and time.
func (m *Mutation) Emit(ctx context.Context, eventType string, subject store.Subject, payload any) error {
	if !slices.Contains(m.Spec.Events, eventType) {
		return fmt.Errorf("mutate: %s may not emit %s", m.Request.Name, eventType)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	seq, err := m.Tx.AppendEvent(ctx, store.NewEvent{
		ID:            m.NewID(),
		Type:          eventType,
		SchemaVersion: 1,
		ActorID:       m.Caller.Actor.ID,
		OnBehalfOfID:  m.Caller.Viewer.PrincipalID,
		Subject:       subject,
		Mutation:      &store.MutationRef{Name: m.Request.Name, ClientMutationID: m.Request.ClientMutationID},
		Payload:       raw,
		Evidence:      m.evidence,
		OccurredAt:    m.Now,
	})
	if err != nil {
		return err
	}
	m.lastSeq = seq
	return nil
}

// Executor runs mutations against one workspace database.
type Executor struct {
	DB       *store.DB
	Clock    domain.Clock
	IDs      domain.IDGenerator
	Catalog  *spec.Catalog
	Handlers map[string]Handler
	// RoleOf returns the workspace role an actor acts with on its own
	// behalf, or store.ErrNotFound when it is not a member.
	RoleOf func(ctx context.Context, a store.Actor) (string, error)
}

// Submit runs a mutation and returns its result. Errors are internal
// failures; every outcome the client should see is a Result.
func (e *Executor) Submit(ctx context.Context, c Caller, req Request) (Result, error) {
	prev, err := e.DB.GetMutationResult(ctx, req.ClientMutationID)
	switch {
	case err == nil && prev.ActorID == c.Actor.ID:
		return fromStored(prev), nil
	case err == nil:
		return rejected(Reject(http.StatusBadRequest, "mutation.id_conflict")), nil
	case !errors.Is(err, store.ErrNotFound):
		return Result{}, err
	}

	m, rej := e.check(c, req)
	if rej != nil {
		return e.storeRejection(ctx, c, req, rej)
	}
	if rej := e.decideAutonomy(ctx, c, m.Spec); rej != nil {
		return e.storeRejection(ctx, c, req, rej)
	}

	var res Result
	err = e.DB.InTx(ctx, func(tx *store.Tx) error {
		if err := tx.LockMutation(ctx, req.ClientMutationID); err != nil {
			return err
		}
		if _, err := tx.GetMutationResult(ctx, req.ClientMutationID); err == nil {
			return store.ErrDuplicateMutation // a concurrent resend finished first
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		m.Tx = tx
		if err := e.Handlers[req.Name](ctx, m); err != nil {
			return err
		}
		seq := m.lastSeq
		if seq == 0 {
			var err error
			if seq, err = tx.LastSeq(ctx); err != nil {
				return err
			}
		}
		res = Result{Status: "applied", Seq: seq, HTTPStatus: http.StatusOK}
		return tx.InsertMutationResult(ctx, toStored(c, req, res, m.Now))
	})
	var r *Rejection
	var conflict *Conflict
	switch {
	case errors.As(err, &r):
		return e.storeRejection(ctx, c, req, r)
	case errors.As(err, &conflict):
		return e.storeConflict(ctx, c, req, conflict)
	case errors.Is(err, store.ErrDuplicateMutation):
		// The same mutation was submitted concurrently and won.
		return e.Submit(ctx, c, req)
	case err != nil:
		return Result{}, err
	}
	return res, nil
}

// check validates the request against the spec and the caller's scopes.
func (e *Executor) check(c Caller, req Request) (*Mutation, *Rejection) {
	s, ok := e.Catalog.Lookup(req.Name)
	if !ok {
		return nil, Reject(http.StatusBadRequest, "mutation.unknown")
	}
	if !s.SupportsVersion(req.Version) {
		return nil, Reject(http.StatusBadRequest, "mutation.version_unsupported")
	}
	if !s.AllowsActor(c.Actor.Kind) {
		return nil, Reject(http.StatusForbidden, "permission.denied")
	}
	for _, scope := range s.Scopes {
		if !c.Has(scope) {
			return nil, Reject(http.StatusForbidden, "permission.scope_missing")
		}
	}
	if _, ok := e.Handlers[req.Name]; !ok {
		return nil, Reject(http.StatusNotImplemented, "mutation.not_implemented")
	}
	var argsErr *spec.ArgsError
	if err := s.ValidateArgs(req.Args); errors.As(err, &argsErr) {
		return nil, InvalidArg(argsErr.Field)
	} else if err != nil {
		return nil, InvalidArg("")
	}
	if len(req.Evidence) > 0 {
		if err := e.Catalog.ValidateEvidence(req.Evidence); errors.As(err, &argsErr) {
			return nil, &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.args_invalid", Detail: "/evidence" + argsErr.Field}
		} else if err != nil {
			return nil, InvalidArg("/evidence")
		}
	}
	return &Mutation{DB: e.DB, RoleOf: e.RoleOf, Caller: c, Request: req, Spec: s, Now: e.Clock.Now(), ids: e.IDs, evidence: req.Evidence}, nil
}

// decideAutonomy applies the autonomy table in specs/mutations/README.md.
// Mutations that would need a proposal are rejected until proposals are
// supported; mutations that can't be proposed are denied.
func (e *Executor) decideAutonomy(ctx context.Context, c Caller, s *spec.Mutation) *Rejection {
	if c.Actor.Kind != "agent" {
		return nil
	}
	agent, err := e.DB.GetAgent(ctx, c.Actor.ID)
	if err != nil {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	switch {
	case agent.AutonomyLevel == "auto":
		return nil
	case agent.AutonomyLevel == "auto_low_risk" && s.Risk == "low":
		return nil
	}
	return Reject(http.StatusForbidden, "permission.denied")
}

func (e *Executor) storeRejection(ctx context.Context, c Caller, req Request, r *Rejection) (Result, error) {
	res := rejected(r)
	if r.HTTPStatus == http.StatusNotImplemented {
		return res, nil // not a decision about this mutation; it may be retried later
	}
	err := e.DB.InTx(ctx, func(tx *store.Tx) error {
		if err := tx.LockMutation(ctx, req.ClientMutationID); err != nil {
			return err
		}
		return tx.InsertMutationResult(ctx, toStored(c, req, res, e.Clock.Now()))
	})
	if errors.Is(err, store.ErrDuplicateMutation) {
		return e.Submit(ctx, c, req)
	}
	return res, err
}

func (e *Executor) storeConflict(ctx context.Context, c Caller, req Request, conflict *Conflict) (Result, error) {
	current, err := json.Marshal(conflict.Current)
	if err != nil {
		return Result{}, err
	}
	var res Result
	err = e.DB.InTx(ctx, func(tx *store.Tx) error {
		if err := tx.LockMutation(ctx, req.ClientMutationID); err != nil {
			return err
		}
		seq, err := tx.LastSeq(ctx)
		if err != nil {
			return err
		}
		res = Result{Status: "conflict", Seq: seq, HTTPStatus: http.StatusOK, Current: current}
		return tx.InsertMutationResult(ctx, toStored(c, req, res, e.Clock.Now()))
	})
	if errors.Is(err, store.ErrDuplicateMutation) {
		return e.Submit(ctx, c, req)
	}
	return res, err
}

func rejected(r *Rejection) Result {
	return Result{Status: "rejected", ReasonKey: r.ReasonKey, Detail: r.Detail, HTTPStatus: r.HTTPStatus}
}

func toStored(c Caller, req Request, r Result, at time.Time) store.MutationResult {
	return store.MutationResult{
		ClientMutationID: req.ClientMutationID, ActorID: c.Actor.ID, Name: req.Name, Version: req.Version,
		Status: r.Status, Seq: r.Seq, ProposalID: r.ProposalID, ReasonKey: r.ReasonKey, Detail: r.Detail,
		HTTPStatus: r.HTTPStatus, Current: r.Current, CreatedAt: at,
	}
}

func fromStored(s store.MutationResult) Result {
	return Result{Status: s.Status, Seq: s.Seq, ProposalID: s.ProposalID, ReasonKey: s.ReasonKey, Detail: s.Detail, HTTPStatus: s.HTTPStatus, Current: s.Current}
}
