package mutate

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

func teamSubject(id string) store.Subject { return store.Subject{Kind: "team", ID: id} }

type teamMemberPayload struct {
	ActorID string `json:"actor_id"`
}

type createTeamArgs struct {
	TeamID        string  `json:"team_id"`
	Key           string  `json:"key"`
	Name          string  `json:"name"`
	DescriptionMD string  `json:"description_md"`
	ColorToken    string  `json:"color_token"`
	Icon          *string `json:"icon"`
}

// createTeam implements specs/mutations/createTeam.md.
func createTeam(ctx context.Context, m *Mutation) error {
	var a createTeamArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	a.Name = domain.NormalizeText(a.Name)
	if !domain.TextLengthBetween(a.Name, 1, 100) {
		return InvalidArg("/name")
	}
	if !domain.TextLengthBetween(a.DescriptionMD, 0, 20000) {
		return InvalidArg("/description_md")
	}
	if a.ColorToken == "" {
		a.ColorToken = "gray"
	}
	if a.Icon != nil && !domain.IsReactionEmoji(*a.Icon) {
		return InvalidArg("/icon")
	}
	if m.Caller.Viewer.Role == "guest" {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "teams", a.TeamID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/team_id"}
	}
	if taken, err := m.Tx.TeamKeyTaken(ctx, a.Key); err != nil {
		return err
	} else if taken {
		return m.Reject("team.key_taken")
	}
	t := store.Team{ID: a.TeamID, Key: a.Key, Name: a.Name, DescriptionMD: domain.NormalizeMarkdown(a.DescriptionMD),
		ColorToken: a.ColorToken, Icon: deref(a.Icon), CreatedAt: m.Now, UpdatedAt: m.Now, Version: 1}
	if err := m.Tx.InsertTeam(ctx, t); err != nil {
		return err
	}
	// The creator joins the team, as its principal and acting actor.
	for _, id := range callerActors(m) {
		if _, err := m.Tx.AddTeamMemberIfMissing(ctx, t.ID, id, m.Caller.Actor.ID, m.Now); err != nil {
			return err
		}
		t.MemberActorIDs = append(t.MemberActorIDs, id)
	}
	slices.Sort(t.MemberActorIDs)
	return m.Emit(ctx, "team.created", teamSubject(t.ID), struct {
		Team wire.Team `json:"team"`
	}{wire.FromTeam(t)})
}

// callerActors returns the caller's principal and, when it acts for
// someone else, its own actor.
func callerActors(m *Mutation) []string {
	ids := []string{m.Caller.Actor.ID}
	if p := m.Caller.Viewer.PrincipalID; p != "" && p != m.Caller.Actor.ID {
		ids = append([]string{p}, ids...)
	}
	return ids
}

// lockManagedTeam locks a team the caller may manage: owners, admins and
// the team's members who aren't guests.
func lockManagedTeam(ctx context.Context, m *Mutation, id string) (store.Team, error) {
	t, err := m.Tx.LockTeam(ctx, m.Caller.Viewer, id)
	if errors.Is(err, store.ErrNotFound) {
		return t, NotFound("team")
	} else if err != nil {
		return t, err
	}
	return t, teamMemberCheck(ctx, m, t.ID)
}

// teamMemberCheck rejects a caller who may not manage team id or move
// projects into it: guests, and members who aren't in the team.
func teamMemberCheck(ctx context.Context, m *Mutation, id string) error {
	switch m.Caller.Viewer.Role {
	case "owner", "admin":
		return nil
	case "guest":
		return Reject(http.StatusForbidden, "permission.denied")
	}
	member, err := m.Tx.IsTeamMember(ctx, m.Caller.Viewer, id)
	if err != nil {
		return err
	}
	if !member {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	return nil
}

type updateTeamArgs struct {
	TeamID string `json:"team_id"`
	Fields struct {
		Name          *string         `json:"name"`
		DescriptionMD *string         `json:"description_md"`
		ColorToken    *string         `json:"color_token"`
		Icon          json.RawMessage `json:"icon"`
	} `json:"fields"`
}

// updateTeam implements specs/mutations/updateTeam.md.
func updateTeam(ctx context.Context, m *Mutation) error {
	var a updateTeamArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if a.Fields.Name != nil {
		name := domain.NormalizeText(*a.Fields.Name)
		if !domain.TextLengthBetween(name, 1, 100) {
			return InvalidArg("/fields/name")
		}
		a.Fields.Name = &name
	}
	if d := a.Fields.DescriptionMD; d != nil && !domain.TextLengthBetween(*d, 0, 20000) {
		return InvalidArg("/fields/description_md")
	}
	icon, err := nullableID(a.Fields.Icon)
	if err != nil || (icon != nil && *icon != nil && !domain.IsReactionEmoji(**icon)) {
		return InvalidArg("/fields/icon")
	}
	t, err := lockManagedTeam(ctx, m, a.TeamID)
	if err != nil {
		return err
	}
	next := t
	changes := map[string]fieldChange{}
	if n := a.Fields.Name; n != nil && *n != t.Name {
		next.Name, changes["name"] = *n, fieldChange{From: t.Name, To: *n}
	}
	if d := a.Fields.DescriptionMD; d != nil {
		if desc := domain.NormalizeMarkdown(*d); desc != t.DescriptionMD {
			next.DescriptionMD, changes["description_md"] = desc, fieldChange{From: t.DescriptionMD, To: desc}
		}
	}
	if c := a.Fields.ColorToken; c != nil && *c != t.ColorToken {
		next.ColorToken, changes["color_token"] = *c, fieldChange{From: t.ColorToken, To: *c}
	}
	if icon != nil {
		if v := deref(*icon); v != t.Icon {
			next.Icon, changes["icon"] = v, fieldChange{From: wire.Nullable(t.Icon), To: wire.Nullable(v)}
		}
	}
	if len(changes) == 0 {
		return nil
	}
	version, err := m.Tx.UpdateTeam(ctx, next, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "team.updated", teamSubject(t.ID), versionedChanges{Changes: changes, Version: version})
}

type teamArgs struct {
	TeamID string `json:"team_id"`
}

// deleteTeam implements specs/mutations/deleteTeam.md.
func deleteTeam(ctx context.Context, m *Mutation) error {
	var a teamArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	t, err := lockManagedTeam(ctx, m, a.TeamID)
	if err != nil {
		return err
	}
	if has, err := m.Tx.TeamHasProjects(ctx, t.ID); err != nil {
		return err
	} else if has {
		return m.Reject("team.has_projects")
	}
	// The team's views go with it.
	views, err := m.Tx.TeamViews(ctx, t.ID)
	if err != nil {
		return err
	}
	for _, w := range views {
		if err := m.Tx.DeleteView(ctx, w.ID); err != nil {
			return err
		}
		if err := emitView(ctx, m, "view.deleted", w, w.Shared, struct{}{}); err != nil {
			return err
		}
	}
	if err := m.Tx.DeleteTeam(ctx, t.ID); err != nil {
		return err
	}
	return m.Emit(ctx, "team.deleted", teamSubject(t.ID), struct{}{})
}

type teamMemberArgs struct {
	TeamID  string `json:"team_id"`
	ActorID string `json:"actor_id"`
}

// addTeamMember implements specs/mutations/addTeamMember.md.
func addTeamMember(ctx context.Context, m *Mutation) error {
	return changeTeamMember(ctx, m, true)
}

// removeTeamMember implements specs/mutations/removeTeamMember.md.
func removeTeamMember(ctx context.Context, m *Mutation) error {
	return changeTeamMember(ctx, m, false)
}

func changeTeamMember(ctx context.Context, m *Mutation, add bool) error {
	var a teamMemberArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	t, err := lockManagedTeam(ctx, m, a.TeamID)
	if err != nil {
		return err
	}
	var changed bool
	event := "team.member_added"
	if add {
		actor, err := m.DB.GetActor(ctx, a.ActorID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && actor.Status != "active") {
			return m.Reject("actor.not_found")
		} else if err != nil {
			return err
		}
		if changed, err = m.Tx.AddTeamMemberIfMissing(ctx, t.ID, a.ActorID, m.Caller.Actor.ID, m.Now); err != nil {
			return err
		}
	} else {
		event = "team.member_removed"
		if changed, err = m.Tx.RemoveTeamMember(ctx, t.ID, a.ActorID); err != nil {
			return err
		}
	}
	if !changed {
		return nil
	}
	// Members who lose access to the team's projects get access.revoked
	// from the event stream, which checks visibility at delivery time.
	return m.Emit(ctx, event, teamSubject(t.ID), teamMemberPayload{ActorID: a.ActorID})
}

// projectTeam resolves the team_id of createProject or updateProject: the
// team must exist, and the caller must be in it unless an owner or admin.
func projectTeam(ctx context.Context, m *Mutation, id string) error {
	if _, err := m.Tx.LockTeam(ctx, m.Caller.Viewer, id); errors.Is(err, store.ErrNotFound) {
		return m.Reject("team.not_found")
	} else if err != nil {
		return err
	}
	return teamMemberCheck(ctx, m, id)
}
