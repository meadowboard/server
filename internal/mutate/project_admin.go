package mutate

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// lockManagedProject locks a project the caller can see and may manage:
// no guests, and on a private project only its members, owners and
// admins.
func lockManagedProject(ctx context.Context, m *Mutation, id string) (store.Project, error) {
	p, err := m.Tx.LockProject(ctx, m.Caller.Viewer, id)
	if errors.Is(err, store.ErrNotFound) {
		return p, NotFound("project")
	}
	if err != nil {
		return p, err
	}
	switch m.Caller.Viewer.Role {
	case "owner", "admin":
		return p, nil
	case "guest":
		return p, Reject(http.StatusForbidden, "permission.denied")
	}
	if p.Visibility == "private" {
		if member, err := m.Tx.IsProjectMember(ctx, m.Caller.Viewer, p.ID); err != nil {
			return p, err
		} else if !member {
			return p, Reject(http.StatusForbidden, "permission.denied")
		}
	}
	return p, nil
}

type updateProjectArgs struct {
	ProjectID string `json:"project_id"`
	Fields    struct {
		Name          *string         `json:"name"`
		Visibility    *string         `json:"visibility"`
		Icon          json.RawMessage `json:"icon"`
		StartsOn      json.RawMessage `json:"starts_on"`
		State         *string         `json:"state"`
		EstimateScale *string         `json:"estimate_scale"`
		Method        *string         `json:"method"`
		TargetOn      json.RawMessage `json:"target_on"`
		DescriptionMD *string         `json:"description_md"`
		LeadActorID   json.RawMessage `json:"lead_actor_id"`
		Features      []string        `json:"features"`
		TeamID        json.RawMessage `json:"team_id"`
	} `json:"fields"`
}

// updateProject implements specs/mutations/updateProject.md.
func updateProject(ctx context.Context, m *Mutation) error {
	var a updateProjectArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if a.Fields.Name != nil {
		name := domain.NormalizeText(*a.Fields.Name)
		if !domain.TextLengthBetween(name, 1, 200) {
			return InvalidArg("/fields/name")
		}
		a.Fields.Name = &name
	}
	p, err := lockManagedProject(ctx, m, a.ProjectID)
	if err != nil {
		return err
	}
	if p.ArchivedAt != nil {
		return Reject(http.StatusBadRequest, "project.archived")
	}
	lead, err := nullableID(a.Fields.LeadActorID)
	if err != nil {
		return InvalidArg("/fields/lead_actor_id")
	}
	team, err := nullableID(a.Fields.TeamID)
	if err != nil {
		return InvalidArg("/fields/team_id")
	}
	icon, err := nullableID(a.Fields.Icon)
	if err != nil || (icon != nil && *icon != nil && !domain.IsReactionEmoji(**icon)) {
		return InvalidArg("/fields/icon")
	}
	starts, err := nullableDate(a.Fields.StartsOn)
	if err != nil {
		return InvalidArg("/fields/starts_on")
	}
	target, err := nullableDate(a.Fields.TargetOn)
	if err != nil {
		return InvalidArg("/fields/target_on")
	}
	next := p
	changes := map[string]fieldChange{}
	if starts != nil {
		if next.StartsOn = *starts; !sameDate(next.StartsOn, p.StartsOn) {
			changes["starts_on"] = fieldChange{From: wire.DatePtr(p.StartsOn), To: wire.DatePtr(next.StartsOn)}
		}
	}
	if target != nil {
		if next.TargetOn = *target; !sameDate(next.TargetOn, p.TargetOn) {
			changes["target_on"] = fieldChange{From: wire.DatePtr(p.TargetOn), To: wire.DatePtr(next.TargetOn)}
		}
	}
	if !domain.DatesInOrder(next.StartsOn, next.TargetOn) {
		return m.Reject("project.dates_invalid")
	}
	if s := a.Fields.State; s != nil && *s != p.State {
		if !domain.IsProjectState(*s) {
			return InvalidArg("/fields/state")
		}
		next.State, changes["state"] = *s, fieldChange{From: p.State, To: *s}
	}
	if s := a.Fields.EstimateScale; s != nil && *s != p.EstimateScale {
		if !domain.IsEstimateScale(*s) {
			return InvalidArg("/fields/estimate_scale")
		}
		next.EstimateScale, changes["estimate_scale"] = *s, fieldChange{From: p.EstimateScale, To: *s}
	}
	if s := a.Fields.Method; s != nil && *s != p.Method {
		if !domain.IsProjectMethod(*s) {
			return InvalidArg("/fields/method")
		}
		next.Method, changes["method"] = *s, fieldChange{From: p.Method, To: *s}
	}
	if n := a.Fields.Name; n != nil && *n != p.Name {
		next.Name, changes["name"] = *n, fieldChange{From: p.Name, To: *n}
	}
	if v := a.Fields.Visibility; v != nil && *v != p.Visibility {
		next.Visibility, changes["visibility"] = *v, fieldChange{From: p.Visibility, To: *v}
	} else {
		a.Fields.Visibility = nil
	}
	if icon != nil {
		if v := deref(*icon); v != p.Icon {
			next.Icon, changes["icon"] = v, fieldChange{From: wire.Nullable(p.Icon), To: wire.Nullable(v)}
		}
	}
	if d := a.Fields.DescriptionMD; d != nil {
		if !domain.TextLengthBetween(*d, 0, 20000) {
			return InvalidArg("/fields/description_md")
		}
		if desc := domain.NormalizeMarkdown(*d); desc != p.DescriptionMD {
			next.DescriptionMD, changes["description_md"] = desc, fieldChange{From: p.DescriptionMD, To: desc}
		}
	}
	if lead != nil {
		if id := deref(*lead); id != p.LeadActorID {
			if id != "" {
				if err := leadCheck(ctx, m, id, p.ID); err != nil {
					return err
				}
			}
			next.LeadActorID, changes["lead_actor_id"] = id, fieldChange{From: wire.Nullable(p.LeadActorID), To: wire.Nullable(id)}
		}
	}
	if a.Fields.Features != nil {
		features, ok := domain.NormalizeProjectFeatures(a.Fields.Features)
		if !ok {
			return InvalidArg("/fields/features")
		}
		if !slices.Equal(features, p.Features) {
			next.Features, changes["features"] = features, fieldChange{From: nonNil(p.Features), To: features}
		}
	}
	if team != nil {
		if id := deref(*team); id != p.TeamID {
			// Moving a project out of a team needs the same standing as
			// moving it in.
			for _, t := range []string{p.TeamID, id} {
				if t == "" {
					continue
				}
				if err := projectTeam(ctx, m, t); err != nil {
					return err
				}
			}
			next.TeamID, changes["team_id"] = id, fieldChange{From: wire.Nullable(p.TeamID), To: wire.Nullable(id)}
		}
	}
	if len(changes) == 0 {
		return nil
	}
	version, err := m.Tx.UpdateProject(ctx, next, m.Now)
	if err != nil {
		return err
	}
	if _, moved := changes["team_id"]; (moved && next.Visibility == "private") || (a.Fields.Visibility != nil && *a.Fields.Visibility == "private") {
		if err := keepAccess(ctx, m, p.ID); err != nil {
			return err
		}
	}
	// Viewers that lose access through a new visibility get access.revoked
	// from the event stream, which checks visibility at delivery time.
	return m.Emit(ctx, "project.updated", projectSubject(p.ID), versionedChanges{Changes: changes, Version: version})
}

// leadCheck verifies that actorID can lead the project: an active member
// of the workspace who can see it.
func leadCheck(ctx context.Context, m *Mutation, actorID, projectID string) error {
	a, err := m.DB.GetActor(ctx, actorID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && a.Status != "active") {
		return m.Reject("project.lead_invalid")
	} else if err != nil {
		return err
	}
	sees, err := assigneeSees(ctx, m, a, projectID, false)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !sees) {
		return m.Reject("project.lead_invalid")
	}
	return err
}

func projectSubject(id string) store.Subject {
	return store.Subject{Kind: "project", ID: id, ProjectID: id}
}

type projectArgs struct {
	ProjectID string `json:"project_id"`
}

// archiveProject implements specs/mutations/archiveProject.md.
func archiveProject(ctx context.Context, m *Mutation) error {
	return setArchived(ctx, m, true)
}

// unarchiveProject implements specs/mutations/unarchiveProject.md.
func unarchiveProject(ctx context.Context, m *Mutation) error {
	return setArchived(ctx, m, false)
}

func setArchived(ctx context.Context, m *Mutation, archive bool) error {
	var a projectArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	p, err := lockManagedProject(ctx, m, a.ProjectID)
	if err != nil {
		return err
	}
	if (p.ArchivedAt != nil) == archive {
		return nil
	}
	var at *time.Time
	if archive {
		at = &m.Now
	}
	version, err := m.Tx.SetProjectArchived(ctx, p.ID, at, m.Now)
	if err != nil {
		return err
	}
	if archive {
		return m.Emit(ctx, "project.archived", projectSubject(p.ID), struct {
			ArchivedAt time.Time `json:"archived_at"`
			Version    int64     `json:"version"`
		}{m.Now, version})
	}
	return m.Emit(ctx, "project.unarchived", projectSubject(p.ID), struct {
		Version int64 `json:"version"`
	}{version})
}

type projectMemberArgs struct {
	ProjectID string `json:"project_id"`
	ActorID   string `json:"actor_id"`
}

type projectMemberPayload struct {
	ActorID string `json:"actor_id"`
}

// addProjectMember implements specs/mutations/addProjectMember.md.
func addProjectMember(ctx context.Context, m *Mutation) error {
	return changeProjectMember(ctx, m, true)
}

// removeProjectMember implements specs/mutations/removeProjectMember.md.
func removeProjectMember(ctx context.Context, m *Mutation) error {
	return changeProjectMember(ctx, m, false)
}

func changeProjectMember(ctx context.Context, m *Mutation, add bool) error {
	var a projectMemberArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	p, err := m.Tx.LockProject(ctx, m.Caller.Viewer, a.ProjectID)
	if errors.Is(err, store.ErrNotFound) {
		return NotFound("project")
	} else if err != nil {
		return err
	}
	// Owners, admins and members of the project manage its members.
	switch m.Caller.Viewer.Role {
	case "owner", "admin":
	case "guest":
		return Reject(http.StatusForbidden, "permission.denied")
	default:
		if member, err := m.Tx.IsProjectMember(ctx, m.Caller.Viewer, p.ID); err != nil {
			return err
		} else if !member {
			return Reject(http.StatusForbidden, "permission.denied")
		}
	}
	if p.ArchivedAt != nil {
		return Reject(http.StatusBadRequest, "project.archived")
	}
	var changed bool
	event := "project.member_added"
	if add {
		actor, err := m.DB.GetActor(ctx, a.ActorID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && actor.Status != "active") {
			return m.Reject("actor.not_found")
		} else if err != nil {
			return err
		}
		if changed, err = m.Tx.AddProjectMemberIfMissing(ctx, p.ID, a.ActorID, m.Caller.Actor.ID, m.Now); err != nil {
			return err
		}
	} else {
		event = "project.member_removed"
		if changed, err = m.Tx.RemoveProjectMember(ctx, p.ID, a.ActorID); err != nil {
			return err
		}
		if changed && p.Visibility == "private" {
			if n, err := m.Tx.ProjectMemberCount(ctx, p.ID); err != nil {
				return err
			} else if n == 0 {
				return m.Reject("project.last_member")
			}
		}
	}
	if !changed {
		return nil
	}
	return m.Emit(ctx, event, projectSubject(p.ID), projectMemberPayload{ActorID: a.ActorID})
}

// keepAccess makes the caller's principal and actor members of a project
// that becomes private, as createProject does for a new private project,
// so that the caller does not lock itself out.
func keepAccess(ctx context.Context, m *Mutation, projectID string) error {
	members := []string{m.Caller.Viewer.PrincipalID, m.Caller.Actor.ID}
	if members[0] == "" || members[0] == members[1] {
		members = members[1:]
	}
	for _, id := range members {
		added, err := m.Tx.AddProjectMemberIfMissing(ctx, projectID, id, m.Caller.Actor.ID, m.Now)
		if err != nil {
			return err
		}
		if !added {
			continue
		}
		if err := m.Emit(ctx, "project.member_added", projectSubject(projectID), projectMemberPayload{ActorID: id}); err != nil {
			return err
		}
	}
	return nil
}
