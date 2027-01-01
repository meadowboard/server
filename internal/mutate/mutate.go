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
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/events"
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
	// ViaApp is the actor id of the installed app that asked a signed-in
	// person's client for this mutation through the app bridge. The API
	// resolves it into the caller before submitting; the executor never
	// reads it.
	ViaApp string `json:"via_app,omitempty"`
}

// Base is what the client based the mutation on.
type Base struct {
	ItemVersion *int64 `json:"item_version,omitempty"`
}

// Caller is who submits a mutation.
type Caller struct {
	Actor  store.Actor
	Viewer store.Viewer
	// BuiltinAgent is set only by the server itself, when it creates a
	// person's built-in agent: createAgent marks the agent with this kind
	// (specs/assistant.md, Identity). Requests never set it.
	BuiltinAgent string
	// AutomationID is set only by the server itself, when an automation's
	// run submits a mutation; every event the mutation writes records it
	// (specs/automations.md). Requests never set it.
	AutomationID string
	// ToolAgentID is the agent whose call of an app's tool the app is
	// answering. The app acts for it, so the agent's autonomy level and
	// pause apply to what the app submits (specs/app-manifest.md, Acting
	// for the caller).
	ToolAgentID string
}

// agentID returns the agent whose autonomy level and pause apply to the
// caller's mutations, or "" when there is none.
func (c Caller) agentID() string {
	if c.Actor.Kind == "agent" {
		return c.Actor.ID
	}
	return c.ToolAgentID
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
	exec     *Executor
	// ref is the client mutation the events refer to; nil for this one.
	// A mutation applied by approving a proposal refers to the approval.
	ref *store.MutationRef
	// proposalID is set when the mutation was turned into a proposal.
	proposalID string
	// onEvent, when set, sees every event the mutation appends, for
	// previewing a change set.
	onEvent func(eventType string, subject store.Subject, payload json.RawMessage)
	// applier is the person applying or previewing the change set this
	// step belongs to; nil for a mutation submitted directly.
	applier *Caller
	// serverWritten marks events the server writes by itself, such as
	// due-date reminders: they have no mutation reference.
	serverWritten bool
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
	// SubjectID is the item or document the values belong to, so that
	// erasing it also clears them from the stored result.
	SubjectID string
	// then runs in the transaction that stores the conflict result, to
	// record the conflict elsewhere (a proposal that could not be applied).
	then func(ctx context.Context, m *Mutation) error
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
	return m.emit(ctx, eventType, subject, payload)
}

// emit appends an event without checking it against the mutation's
// declared events, for the proposal events the executor itself adds.
func (m *Mutation) emit(ctx context.Context, eventType string, subject store.Subject, payload any) error {
	return m.emitScoped(ctx, eventType, subject, payload, "")
}

// EmitToAdmins is Emit for events only workspace owners and admins may
// see, such as token.revoked.
func (m *Mutation) EmitToAdmins(ctx context.Context, eventType string, subject store.Subject, payload any) error {
	if !slices.Contains(m.Spec.Events, eventType) {
		return fmt.Errorf("mutate: %s may not emit %s", m.Request.Name, eventType)
	}
	return m.emitScoped(ctx, eventType, subject, payload, store.VisibilityAdmins)
}

// EmitToPerson is Emit for events only one person may see, such as
// item.watch_changed.
func (m *Mutation) EmitToPerson(ctx context.Context, eventType string, subject store.Subject, personID string, payload any) error {
	if !slices.Contains(m.Spec.Events, eventType) {
		return fmt.Errorf("mutate: %s may not emit %s", m.Request.Name, eventType)
	}
	return m.emitTo(ctx, eventType, subject, payload, store.VisibilityPerson, personID)
}

func (m *Mutation) emitScoped(ctx context.Context, eventType string, subject store.Subject, payload any, visibility string) error {
	return m.emitTo(ctx, eventType, subject, payload, visibility, "")
}

// emitTo appends an event, then applies the rules that react to it, such
// as automatic watching, in the same transaction.
func (m *Mutation) emitTo(ctx context.Context, eventType string, subject store.Subject, payload any, visibility, audience string, outbox ...string) error {
	ref := m.ref
	if ref == nil && !m.serverWritten {
		ref = &store.MutationRef{Name: m.Request.Name, ClientMutationID: m.Request.ClientMutationID}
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
		Mutation:      ref,
		Payload:       raw,
		Visibility:    visibility,
		Audience:      audience,
		Evidence:      m.evidence,
		OccurredAt:    m.Now,
		AutomationID:  m.Caller.AutomationID,
		MayTrigger:    m.Spec.Config == nil,
		Outbox:        outbox,
	})
	if err != nil {
		return err
	}
	if eventType == "notification.created" {
		// A side effect for someone else; the mutation's result keeps
		// pointing at its own last event.
		return nil
	}
	m.lastSeq = seq
	if m.onEvent != nil {
		m.onEvent(eventType, subject, raw)
	}
	if strings.HasPrefix(eventType, "notification.") {
		return nil
	}
	if err := watchAutomatically(ctx, m, eventType, subject, raw); err != nil {
		return err
	}
	return notify(ctx, m, seq, eventType, subject, raw)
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
	// WorkspaceID is the workspace the database belongs to, for events
	// embedded in notifications.
	WorkspaceID string
	// Admins returns the active human owners and admins of the workspace,
	// who are asked to review proposals that no human asked for.
	Admins func(ctx context.Context) ([]string, error)
	// Push says whether this deployment sends push notifications, so new
	// notifications get an outbox row for each of the person's devices.
	Push bool
	// Members is the control plane's membership of the workspace, for
	// changeMemberRole and removeMember; they are not available without
	// it.
	Members MemberDirectory
	// InvitationEmails says whether this deployment emails invitations,
	// so invitation.created gets an outbox row for the email.
	InvitationEmails bool
	// Message returns a message from the server's catalogue in a locale,
	// for names the server gives things it creates, such as built-in
	// agents. Without it names are stored as msg:<key>.
	Message func(locale, key string) string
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
	if created, ok := uuidV7Time(req.ClientMutationID); ok && created.Before(e.Clock.Now().Add(-ResultRetention)) {
		// Its result may have been forgotten; applying it now could apply
		// it twice (specs/mutations/README.md, Idempotency).
		return rejected(Reject(http.StatusBadRequest, "mutation.too_old")), nil
	}

	m, propose, rej := e.check(c, req)
	if rej == nil {
		rej = e.checkPaused(ctx, c)
	}
	if rej != nil {
		return e.storeRejection(ctx, c, req, rej)
	}
	if !propose {
		if propose, rej = e.decideAutonomy(ctx, c, m.Spec); rej != nil {
			return e.storeRejection(ctx, c, req, rej)
		}
	}
	handler := e.Handlers[req.Name]
	if propose {
		handler = autoPropose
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
		if err := handler(ctx, m); err != nil {
			return err
		}
		if m.Spec.Config != nil && !propose && m.lastSeq != 0 {
			// It changed the configuration (specs/config.md, Version).
			if _, err := tx.BumpConfigVersion(ctx, m.Now); err != nil {
				return err
			}
		}
		seq := m.lastSeq
		if seq == 0 {
			var err error
			if seq, err = tx.LastSeq(ctx); err != nil {
				return err
			}
		}
		res = Result{Status: "applied", Seq: seq, HTTPStatus: http.StatusOK}
		res.ProposalID = m.proposalID
		if propose {
			res.Status = "proposed"
		}
		return tx.InsertMutationResult(ctx, toStored(c, req, res, m.Now))
	})
	var r *Rejection
	var conflict *Conflict
	switch {
	case errors.As(err, &r):
		return e.storeRejection(ctx, c, req, r)
	case errors.As(err, &conflict):
		return e.storeConflict(ctx, m, conflict)
	case errors.Is(err, store.ErrDuplicateMutation):
		// The same mutation was submitted concurrently and won.
		return e.Submit(ctx, c, req)
	case err != nil:
		return Result{}, err
	}
	if slices.Contains(memberMutations, req.Name) && res.Status == "applied" {
		// The new role applies to the next request (specs/members.md).
		if err := events.ApplyMemberChanges(ctx, e.DB, e.Members, e.WorkspaceID, e.Clock.Now()); err != nil {
			return Result{}, err
		}
	}
	return res, nil
}

// check validates the request against the spec and the caller's scopes.
// It reports whether the mutation must be proposed: the caller lacks a
// scope for it but may propose it.
func (e *Executor) check(c Caller, req Request) (*Mutation, bool, *Rejection) {
	s, ok := e.Catalog.Lookup(req.Name)
	if !ok {
		return nil, false, Reject(http.StatusBadRequest, "mutation.unknown")
	}
	if !s.SupportsVersion(req.Version) {
		return nil, false, Reject(http.StatusBadRequest, "mutation.version_unsupported")
	}
	if !s.AllowsActor(c.Actor.Kind) {
		return nil, false, Reject(http.StatusForbidden, "permission.denied")
	}
	propose := false
	for _, scope := range s.Scopes {
		switch {
		case hasScope(c, scope):
		case s.Proposable && c.Has("items:propose"):
			propose = true
		default:
			return nil, false, Reject(http.StatusForbidden, "permission.scope_missing")
		}
	}
	if _, ok := e.Handlers[req.Name]; !ok {
		return nil, false, Reject(http.StatusNotImplemented, "mutation.not_implemented")
	}
	var argsErr *spec.ArgsError
	if err := s.ValidateArgs(req.Args); errors.As(err, &argsErr) {
		if req.Name == "createProposal" && argsErr.Field == "/mutation/name" {
			return nil, false, Reject(http.StatusBadRequest, "mutation.unknown") // not a mutation that can be proposed
		}
		return nil, false, InvalidArg(argsErr.Field)
	} else if err != nil {
		return nil, false, InvalidArg("")
	}
	if len(req.Evidence) > 0 {
		if err := e.Catalog.ValidateEvidence(req.Evidence); errors.As(err, &argsErr) {
			return nil, false, &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.args_invalid", Detail: "/evidence" + argsErr.Field}
		} else if err != nil {
			return nil, false, InvalidArg("/evidence")
		}
	}
	return &Mutation{DB: e.DB, RoleOf: e.RoleOf, Caller: c, Request: req, Spec: s, Now: e.Clock.Now(), ids: e.IDs, evidence: req.Evidence, exec: e}, propose, nil
}

// hasScope reports whether the caller holds scope. items:write also
// allows proposing, and projects:write drafting change sets.
func hasScope(c Caller, scope string) bool {
	return c.Has(scope) || (scope == "items:propose" && c.Has("items:write")) || (scope == "config:propose" && c.Has("projects:write"))
}

// draftingMutations write change sets, which change nothing until a human
// applies them.
var draftingMutations = []string{"createChangeSet", "updateChangeSet", "discardChangeSet"}

// claimMutations say who is working on an item, which changes nothing
// about the item itself, so no autonomy level holds them back
// (specs/mutations/README.md, Autonomy).
var claimMutations = []string{"claimItem", "releaseClaim"}

// timeMutations record time spent on an item, which changes nothing about
// the item either (specs/time-tracking.md, Agents).
var timeMutations = []string{"logWork", "startTimer", "stopTimer", "discardTimer"}

// checkPaused rejects every mutation of an agent a person paused, proposals
// included (specs/mutations/pauseAgent.md).
func (e *Executor) checkPaused(ctx context.Context, c Caller) *Rejection {
	id := c.agentID()
	if id == "" {
		return nil
	}
	agent, err := e.DB.GetAgent(ctx, id)
	if err == nil && agent.PausedAt != nil {
		return Reject(http.StatusForbidden, "agent.paused")
	}
	return nil
}

// decideAutonomy applies the autonomy table in specs/mutations/README.md
// and reports whether the mutation must be proposed. Mutations that can't
// be proposed are denied. Proposing itself, drafting a change set, claiming
// an item and logging time are never held back: none of them changes the
// work.
func (e *Executor) decideAutonomy(ctx context.Context, c Caller, s *spec.Mutation) (bool, *Rejection) {
	id := c.agentID()
	if id == "" || s.Name == "createProposal" || slices.Contains(draftingMutations, s.Name) || slices.Contains(claimMutations, s.Name) ||
		slices.Contains(timeMutations, s.Name) {
		return false, nil
	}
	agent, err := e.DB.GetAgent(ctx, id)
	if err != nil {
		return false, Reject(http.StatusForbidden, "permission.denied")
	}
	switch {
	case agent.AutonomyLevel == "auto":
		return false, nil
	case agent.AutonomyLevel == "auto_low_risk" && s.Risk == "low":
		return false, nil
	case s.Proposable:
		return true, nil
	}
	return false, Reject(http.StatusForbidden, "permission.denied")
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

func (e *Executor) storeConflict(ctx context.Context, m *Mutation, conflict *Conflict) (Result, error) {
	c, req := m.Caller, m.Request
	current, err := json.Marshal(conflict.Current)
	if err != nil {
		return Result{}, err
	}
	var res Result
	err = e.DB.InTx(ctx, func(tx *store.Tx) error {
		if err := tx.LockMutation(ctx, req.ClientMutationID); err != nil {
			return err
		}
		if _, err := tx.GetMutationResult(ctx, req.ClientMutationID); err == nil {
			return store.ErrDuplicateMutation
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		m.Tx, m.lastSeq = tx, 0
		if conflict.then != nil {
			if err := conflict.then(ctx, m); err != nil {
				return err
			}
		}
		seq := m.lastSeq
		if seq == 0 {
			if seq, err = tx.LastSeq(ctx); err != nil {
				return err
			}
		}
		res = Result{Status: "conflict", Seq: seq, HTTPStatus: http.StatusOK, Current: current}
		stored := toStored(c, req, res, e.Clock.Now())
		stored.SubjectID = conflict.SubjectID
		return tx.InsertMutationResult(ctx, stored)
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

// ResultRetention is how long mutation results are kept under their
// client_mutation_id (specs/events.md, Retention).
const ResultRetention = 90 * 24 * time.Hour

// uuidV7Time returns the creation time a UUIDv7 carries in its first 48
// bits, in milliseconds since the Unix epoch. It reports false for ids of
// other versions.
func uuidV7Time(id string) (time.Time, bool) {
	u, err := uuid.Parse(id)
	if err != nil || u.Version() != 7 {
		return time.Time{}, false
	}
	var ms int64
	for _, b := range u[:6] {
		ms = ms<<8 | int64(b)
	}
	return time.UnixMilli(ms), true
}
