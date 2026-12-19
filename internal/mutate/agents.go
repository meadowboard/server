package mutate

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// requireSession rejects callers that aren't a human signed in with a
// session: agent management is never done with an access token.
func requireSession(m *Mutation) error {
	if m.Caller.Actor.Kind != "human" || !m.Caller.Viewer.AllScopes {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	return nil
}

// privileged reports whether the caller is a workspace owner or admin.
func privileged(m *Mutation) bool {
	return m.Caller.Viewer.Role == "owner" || m.Caller.Viewer.Role == "admin"
}

// checkOwner rejects an owner that isn't an active human member.
func checkOwner(ctx context.Context, m *Mutation, id string) error {
	a, err := m.DB.GetActor(ctx, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (a.Kind != "human" || a.Status != "active")) {
		return m.Reject("agent.owner_not_human")
	}
	if err != nil {
		return err
	}
	role, err := m.RoleOf(ctx, a)
	if errors.Is(err, store.ErrNotFound) || (err == nil && role == "guest") {
		return m.Reject("agent.owner_not_human")
	}
	return err
}

// checkGrant applies the limits on what members may give an agent: no
// autonomy auto, no confidential:read and no other owner. An agent an
// admin made auto or gave confidential:read keeps that grant only with the
// scopes the admin chose, so a member may narrow its scopes but not add
// one. was is the agent before the change; empty when it is being created.
func checkGrant(m *Mutation, was, now store.AgentRecord) error {
	if privileged(m) {
		return nil
	}
	elevated := now.AutonomyLevel == "auto" || slices.Contains(now.GrantedScopes, "confidential:read")
	widened := slices.ContainsFunc(now.GrantedScopes, func(s string) bool { return !slices.Contains(was.GrantedScopes, s) })
	if now.AutonomyLevel == "auto" && was.AutonomyLevel != "auto" ||
		slices.Contains(now.GrantedScopes, "confidential:read") && !slices.Contains(was.GrantedScopes, "confidential:read") ||
		elevated && widened ||
		now.OwnerActorID != was.OwnerActorID && now.OwnerActorID != m.Caller.Viewer.PrincipalID {
		return m.Reject("agent.grant_not_allowed")
	}
	return nil
}

type createAgentArgs struct {
	AgentID       string   `json:"agent_id"`
	DisplayName   string   `json:"display_name"`
	Description   string   `json:"description"`
	OwnerActorID  string   `json:"owner_actor_id"`
	AutonomyLevel string   `json:"autonomy_level"`
	GrantedScopes []string `json:"granted_scopes"`
	ModelHint     *string  `json:"model_hint"`
}

type actorCreatedPayload struct {
	Actor wire.Actor         `json:"actor"`
	Agent *wire.AgentDetails `json:"agent,omitempty"`
}

// createAgent implements specs/mutations/createAgent.md.
func createAgent(ctx context.Context, m *Mutation) error {
	var a createAgentArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if err := requireSession(m); err != nil {
		return err
	}
	if m.Caller.Viewer.Role == "guest" {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	rec := store.AgentRecord{
		Agent: store.Agent{ActorID: a.AgentID, OwnerActorID: a.OwnerActorID, Description: domain.NormalizeText(a.Description),
			AutonomyLevel: a.AutonomyLevel, GrantedScopes: slices.Sorted(slices.Values(a.GrantedScopes))},
		DisplayName: domain.NormalizeText(a.DisplayName),
		Status:      "active",
		ModelHint:   a.ModelHint,
	}
	if rec.OwnerActorID == "" {
		rec.OwnerActorID = m.Caller.Viewer.PrincipalID
	}
	if kind := m.Caller.BuiltinAgent; kind != "" {
		if rec.OwnerActorID != m.Caller.Viewer.PrincipalID {
			return m.Reject("agent.grant_not_allowed")
		}
		rec.Builtin = &kind
		if taken, err := m.Tx.BuiltinAgentTaken(ctx, rec.OwnerActorID, kind); err != nil {
			return err
		} else if taken {
			return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/agent_id"}
		}
	}
	if rec.AutonomyLevel == "" {
		rec.AutonomyLevel = "propose"
	}
	if err := validAgentText(&rec, "/"); err != nil {
		return err
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "actors", a.AgentID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/agent_id"}
	}
	if err := checkGrant(m, store.AgentRecord{Agent: store.Agent{OwnerActorID: m.Caller.Viewer.PrincipalID}}, rec); err != nil {
		return err
	}
	if err := checkOwner(ctx, m, rec.OwnerActorID); err != nil {
		return err
	}
	if err := m.Tx.InsertAgentRecord(ctx, rec, m.Now); err != nil {
		return err
	}
	actor, details := wire.FromAgent(rec)
	return m.Emit(ctx, "actor.created", agentSubject(rec.ActorID), actorCreatedPayload{Actor: actor, Agent: &details})
}

// validAgentText normalizes and checks an agent's free-text fields. prefix
// is the JSON pointer of the object holding them.
func validAgentText(rec *store.AgentRecord, prefix string) error {
	if !domain.TextLengthBetween(rec.DisplayName, 1, 100) {
		return InvalidArg(prefix + "display_name")
	}
	if !domain.TextLengthBetween(rec.Description, 0, 2000) {
		return InvalidArg(prefix + "description")
	}
	if rec.ModelHint != nil {
		h := domain.NormalizeText(*rec.ModelHint)
		if !domain.TextLengthBetween(h, 0, 200) {
			return InvalidArg(prefix + "model_hint")
		}
		rec.ModelHint = &h
		if h == "" {
			rec.ModelHint = nil
		}
	}
	return nil
}

func agentSubject(id string) store.Subject { return store.Subject{Kind: "actor", ID: id} }

// lockManagedAgent locks an agent the caller owns or, as an admin or
// owner of the workspace, manages.
func lockManagedAgent(ctx context.Context, m *Mutation, id string) (store.AgentRecord, error) {
	if err := requireSession(m); err != nil {
		return store.AgentRecord{}, err
	}
	rec, err := m.Tx.LockAgent(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return rec, m.Reject("agent.not_found")
	}
	if err != nil {
		return rec, err
	}
	if rec.OwnerActorID != m.Caller.Viewer.PrincipalID && !privileged(m) {
		return rec, m.Reject("agent.not_allowed")
	}
	return rec, nil
}

type updateAgentArgs struct {
	AgentID string `json:"agent_id"`
	Fields  struct {
		DisplayName   *string   `json:"display_name"`
		Description   *string   `json:"description"`
		OwnerActorID  *string   `json:"owner_actor_id"`
		AutonomyLevel *string   `json:"autonomy_level"`
		GrantedScopes *[]string `json:"granted_scopes"`
		ModelHint     *string   `json:"model_hint"`
	} `json:"fields"`
	// modelHintSet tells an explicit null apart from an absent field.
	modelHintSet bool
}

type tokenRevokedPayload struct {
	TokenID string `json:"token_id"`
}

// updateAgent implements specs/mutations/updateAgent.md.
func updateAgent(ctx context.Context, m *Mutation) error {
	var a updateAgentArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	var raw struct {
		Fields map[string]any `json:"fields"`
	}
	if err := m.DecodeArgs(&raw); err != nil {
		return InvalidArg("")
	}
	_, a.modelHintSet = raw.Fields["model_hint"]

	was, err := lockManagedAgent(ctx, m, a.AgentID)
	if err != nil {
		return err
	}
	if was.Builtin != nil {
		return m.Reject("agent.builtin")
	}
	now := was
	now.GrantedScopes = slices.Clone(was.GrantedScopes)
	f := a.Fields
	if f.DisplayName != nil {
		now.DisplayName = domain.NormalizeText(*f.DisplayName)
	}
	if f.Description != nil {
		now.Description = domain.NormalizeText(*f.Description)
	}
	if f.OwnerActorID != nil {
		now.OwnerActorID = *f.OwnerActorID
	}
	if f.AutonomyLevel != nil {
		now.AutonomyLevel = *f.AutonomyLevel
	}
	if f.GrantedScopes != nil {
		now.GrantedScopes = slices.Sorted(slices.Values(*f.GrantedScopes))
	}
	if a.modelHintSet {
		now.ModelHint = f.ModelHint
	}
	if err := validAgentText(&now, "/fields/"); err != nil {
		return err
	}
	if err := checkGrant(m, was, now); err != nil {
		return err
	}

	changes := map[string]fieldChange{}
	if now.DisplayName != was.DisplayName {
		changes["display_name"] = fieldChange{From: was.DisplayName, To: now.DisplayName}
	}
	if now.Description != was.Description {
		changes["description"] = fieldChange{From: wire.Nullable(was.Description), To: wire.Nullable(now.Description)}
	}
	if now.OwnerActorID != was.OwnerActorID {
		if err := checkOwner(ctx, m, now.OwnerActorID); err != nil {
			return err
		}
		changes["owner_actor_id"] = fieldChange{From: was.OwnerActorID, To: now.OwnerActorID}
	}
	if now.AutonomyLevel != was.AutonomyLevel {
		changes["autonomy_level"] = fieldChange{From: was.AutonomyLevel, To: now.AutonomyLevel}
	}
	wasScopes := slices.Sorted(slices.Values(was.GrantedScopes))
	if !slices.Equal(now.GrantedScopes, wasScopes) {
		changes["granted_scopes"] = fieldChange{From: nonNil(wasScopes), To: nonNil(now.GrantedScopes)}
	}
	if !equalPtr(now.ModelHint, was.ModelHint) {
		changes["model_hint"] = fieldChange{From: was.ModelHint, To: now.ModelHint}
	}
	if len(changes) == 0 {
		return nil
	}
	if err := m.Tx.UpdateAgentRecord(ctx, now, m.Now); err != nil {
		return err
	}
	if err := m.Emit(ctx, "agent.updated", agentSubject(now.ActorID), changesPayload{Changes: changes}); err != nil {
		return err
	}

	// Tokens act on the owner's behalf, so a new owner invalidates them
	// all; otherwise only tokens carrying a removed scope go.
	var keep []string
	if _, ownerChanged := changes["owner_actor_id"]; !ownerChanged {
		if _, scopesChanged := changes["granted_scopes"]; !scopesChanged {
			return nil
		}
		keep = nonNil(now.GrantedScopes)
	}
	return revokeTokens(ctx, m, now.ActorID, keep)
}

// revokeTokens revokes an agent's tokens (see store.Tx.RevokeTokens) with a
// token.revoked event for each.
func revokeTokens(ctx context.Context, m *Mutation, agentID string, keep []string) error {
	ids, err := m.Tx.RevokeTokens(ctx, agentID, keep, m.Now)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := m.EmitToAdmins(ctx, "token.revoked", agentSubject(agentID), tokenRevokedPayload{TokenID: id}); err != nil {
			return err
		}
	}
	return nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func equalPtr(a, b *string) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

type agentArgs struct {
	AgentID string `json:"agent_id"`
}

type proposalSupersededPayload struct {
	SupersededBy *string `json:"superseded_by_proposal_id"`
}

// disableAgent implements specs/mutations/disableAgent.md.
func disableAgent(ctx context.Context, m *Mutation) error {
	var a agentArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	rec, err := lockManagedAgent(ctx, m, a.AgentID)
	if err != nil {
		return err
	}
	if rec.Status == "disabled" {
		return nil
	}
	if err := m.Tx.SetActorStatus(ctx, rec.ActorID, "disabled", m.Now); err != nil {
		return err
	}
	if err := m.Emit(ctx, "actor.disabled", agentSubject(rec.ActorID), struct{}{}); err != nil {
		return err
	}
	if err := m.Tx.RevokeOAuthClients(ctx, rec.ActorID, m.Now); err != nil {
		return err
	}
	if err := revokeTokens(ctx, m, rec.ActorID, nil); err != nil {
		return err
	}
	superseded, err := m.Tx.SupersedeOpenProposals(ctx, rec.ActorID, m.Now)
	if err != nil {
		return err
	}
	for _, s := range superseded {
		if err := m.Emit(ctx, "proposal.superseded", s, proposalSupersededPayload{}); err != nil {
			return err
		}
	}
	return nil
}

// enableAgent implements specs/mutations/enableAgent.md.
func enableAgent(ctx context.Context, m *Mutation) error {
	var a agentArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	rec, err := lockManagedAgent(ctx, m, a.AgentID)
	if err != nil {
		return err
	}
	if rec.Status == "active" {
		return nil
	}
	if err := m.Tx.SetActorStatus(ctx, rec.ActorID, "active", m.Now); err != nil {
		return err
	}
	return m.Emit(ctx, "actor.enabled", agentSubject(rec.ActorID), struct{}{})
}

// pauseAgent implements specs/mutations/pauseAgent.md.
func pauseAgent(ctx context.Context, m *Mutation) error {
	var a agentArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	rec, err := lockManagedAgent(ctx, m, a.AgentID)
	if err != nil {
		return err
	}
	if rec.PausedAt != nil {
		return nil
	}
	now := m.Now
	if err := m.Tx.SetAgentPause(ctx, rec.ActorID, &now); err != nil {
		return err
	}
	return m.Emit(ctx, "agent.paused", agentSubject(rec.ActorID), agentPausedPayload{PausedAt: now})
}

type agentPausedPayload struct {
	PausedAt time.Time `json:"paused_at"`
}

// resumeAgent implements specs/mutations/resumeAgent.md.
func resumeAgent(ctx context.Context, m *Mutation) error {
	var a agentArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	rec, err := lockManagedAgent(ctx, m, a.AgentID)
	if err != nil {
		return err
	}
	if rec.PausedAt == nil {
		return nil
	}
	if err := m.Tx.SetAgentPause(ctx, rec.ActorID, nil); err != nil {
		return err
	}
	return m.Emit(ctx, "agent.resumed", agentSubject(rec.ActorID), struct{}{})
}
