package mutate

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/meadowboard/server/internal/store"
)

// Applier is the caller who makes the mutation take effect: the caller
// of a mutation submitted directly, or the person applying or previewing
// the change set a step belongs to.
func (m *Mutation) Applier() Caller {
	if m.applier != nil {
		return *m.applier
	}
	return m.Caller
}

// BuiltinAgentSpec describes the built-in agent a mutation may create
// for a person.
type BuiltinAgentSpec struct {
	Kind          string // the agents.builtin value
	DisplayName   string
	AutonomyLevel string
	GrantedScopes []string
}

// ensureBuiltinAgent returns the actor id of person's built-in agent of
// spec's kind, creating it in m's transaction through createAgent when
// they have none. The created agent's actor.created event has person as
// actor and refers to m's mutation. person must be a human caller with a
// session.
func ensureBuiltinAgent(ctx context.Context, m *Mutation, person Caller, b BuiltinAgentSpec) (string, error) {
	id, err := m.Tx.LockBuiltinAgent(ctx, person.Viewer.PrincipalID, b.Kind)
	if !errors.Is(err, store.ErrNotFound) {
		return id, err
	}
	s, ok := m.exec.Catalog.Lookup("createAgent")
	if !ok {
		return "", errors.New("mutate: createAgent is not in the catalogue")
	}
	id = m.ids.NewID().String()
	args, err := json.Marshal(map[string]any{"agent_id": id, "display_name": b.DisplayName,
		"autonomy_level": b.AutonomyLevel, "granted_scopes": b.GrantedScopes})
	if err != nil {
		return "", err
	}
	ref := m.ref
	if ref == nil {
		ref = &store.MutationRef{Name: m.Request.Name, ClientMutationID: m.Request.ClientMutationID}
	}
	caller := person
	caller.BuiltinAgent = b.Kind
	nested := &Mutation{Tx: m.Tx, DB: m.DB, RoleOf: m.RoleOf, Caller: caller, Spec: s, Now: m.Now, ids: m.ids, exec: m.exec,
		ref: ref, onEvent: m.onEvent,
		Request: Request{ClientMutationID: ref.ClientMutationID, Name: "createAgent", Version: 1, Args: args}}
	if err := createAgent(ctx, nested); err != nil {
		return "", err
	}
	m.lastSeq = max(m.lastSeq, nested.lastSeq)
	return id, nil
}
