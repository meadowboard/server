package mutate

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/domain/rank"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type createItemArgs struct {
	ItemID          string     `json:"item_id"`
	ProjectID       string     `json:"project_id"`
	Title           string     `json:"title"`
	BodyMD          string     `json:"body_md"`
	StatusID        string     `json:"status_id"`
	Priority        int        `json:"priority"`
	AssigneeActorID *string    `json:"assignee_actor_id"`
	ParentItemID    *string    `json:"parent_item_id"`
	CycleID         *string    `json:"cycle_id"`
	LabelIDs        []string   `json:"label_ids"`
	Confidential    bool       `json:"confidential"`
	EmbargoUntil    *time.Time `json:"embargo_until"`
}

type itemCreatedPayload struct {
	Item wire.Item `json:"item"`
}

// lockOpenProject locks a project the caller can see and rejects archived
// projects. Guests may only comment (specs/permissions.md#writes).
func lockOpenProject(ctx context.Context, m *Mutation, projectID string) (store.Project, error) {
	p, err := m.Tx.LockProject(ctx, m.Caller.Viewer, projectID)
	if errors.Is(err, store.ErrNotFound) {
		return p, NotFound("project")
	}
	if err != nil {
		return p, err
	}
	if m.Caller.Viewer.Role == "guest" && !guestMayWrite[m.Spec.Name] {
		return p, Reject(http.StatusForbidden, "permission.denied")
	}
	if p.ArchivedAt != nil {
		return p, Reject(http.StatusBadRequest, "project.archived")
	}
	return p, nil
}

// guestMayWrite lists the mutations guests may submit.
var guestMayWrite = map[string]bool{"addComment": true, "editComment": true, "deleteComment": true}

// lockItem locks an item the caller can see, in a project that is not
// archived.
func lockItem(ctx context.Context, m *Mutation, itemID string) (store.Item, error) {
	it, err := m.Tx.LockItem(ctx, m.Caller.Viewer, itemID)
	if errors.Is(err, store.ErrNotFound) {
		return it, NotFound("item")
	}
	if err != nil {
		return it, err
	}
	if _, err := lockOpenProject(ctx, m, it.ProjectID); err != nil {
		return it, err
	}
	return it, nil
}

// author is who this mutation's changes are recorded as, so the three-way
// checks can ignore the client's own earlier changes.
func author(m *Mutation) store.Author {
	return store.Author{ActorID: m.Caller.Actor.ID, OnBehalfOfID: m.Caller.Viewer.PrincipalID}
}

// checkConflict returns a Conflict when field changed after the client's
// base version of the item.
func checkConflict(ctx context.Context, m *Mutation, it store.Item, field string, current any) error {
	return checkConflicts(ctx, m, it, map[string]any{field: current})
}

// checkConflicts returns a Conflict carrying the current values of the
// fields (keys of current) that someone else changed after the client's
// base version.
func checkConflicts(ctx context.Context, m *Mutation, it store.Item, current map[string]any) error {
	base := m.Request.Base
	if base == nil || base.ItemVersion == nil || *base.ItemVersion >= it.Version {
		return nil
	}
	conflict := &Conflict{Current: map[string]any{}}
	for field, value := range current {
		changed, err := m.Tx.ItemFieldChangedSince(ctx, it.ID, *base.ItemVersion, field, author(m))
		if err != nil {
			return err
		}
		if changed {
			conflict.Current[field] = value
		}
	}
	if len(conflict.Current) == 0 {
		return nil
	}
	conflict.Current["version"] = it.Version
	return conflict
}

// assigneeCheck verifies that actorID may be assigned to an item: an
// active member of the workspace who can see it.
func assigneeCheck(ctx context.Context, m *Mutation, actorID string, project store.Project, restricted bool) error {
	a, err := m.DB.GetActor(ctx, actorID)
	if errors.Is(err, store.ErrNotFound) {
		return m.Reject("assignee.not_member")
	}
	if err != nil {
		return err
	}
	if a.Status != "active" {
		return m.Reject("assignee.not_member")
	}
	role, err := m.RoleOf(ctx, a)
	if errors.Is(err, store.ErrNotFound) {
		return m.Reject("assignee.not_member")
	}
	if err != nil {
		return err
	}
	v := store.Viewer{ActorID: a.ID, PrincipalID: a.ID, Role: role, AllScopes: a.Kind == "human", Now: m.Now}
	if a.Kind == "agent" {
		agent, err := m.DB.GetAgent(ctx, a.ID)
		if err != nil {
			return err
		}
		v.Scopes = agent.GrantedScopes
	}
	// Being assigned gives explicit access to a restricted item, so the
	// assignee needs to see the project and, for a restricted item, to be
	// allowed confidential items at all.
	if _, err := m.DB.GetProject(ctx, v, project.ID); errors.Is(err, store.ErrNotFound) || (restricted && !v.ConfidentialRead()) {
		if _, ok := m.Spec.Reasons["assignee.cannot_see_item"]; ok {
			return m.Reject("assignee.cannot_see_item")
		}
		return m.Reject("assignee.not_member")
	} else if err != nil {
		return err
	}
	return nil
}

// createItem implements specs/mutations/createItem.md.
func createItem(ctx context.Context, m *Mutation) error {
	var a createItemArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	a.Title = domain.NormalizeText(a.Title)
	if !domain.TextLengthBetween(a.Title, 1, 500) {
		return InvalidArg("/title")
	}
	a.BodyMD = domain.NormalizeMarkdown(a.BodyMD)
	project, err := lockOpenProject(ctx, m, a.ProjectID)
	if err != nil {
		return err
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "items", a.ItemID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/item_id"}
	}
	restricted := a.Confidential || (a.EmbargoUntil != nil && a.EmbargoUntil.After(m.Now))
	if (a.Confidential || a.EmbargoUntil != nil) && !m.Caller.Viewer.ConfidentialRead() {
		return m.Reject("item.confidential_not_allowed")
	}
	if a.StatusID == "" {
		for _, cat := range []string{"backlog", "todo"} {
			if a.StatusID, err = m.Tx.FirstStatusInCategory(ctx, project.ID, cat); err != nil {
				return err
			}
			if a.StatusID != "" {
				break
			}
		}
	} else if p, ok, err := m.Tx.StatusProject(ctx, a.StatusID); err != nil {
		return err
	} else if !ok || p != project.ID {
		return m.Reject("status.not_in_project")
	}
	for _, l := range a.LabelIDs {
		if p, ok, err := m.Tx.ProjectOfEntity(ctx, "labels", l); err != nil {
			return err
		} else if !ok || p != project.ID {
			return m.Reject("label.not_in_project")
		}
	}
	if a.CycleID != nil {
		if p, ok, err := m.Tx.ProjectOfEntity(ctx, "cycles", *a.CycleID); err != nil {
			return err
		} else if !ok || p != project.ID {
			return m.Reject("cycle.not_in_project")
		}
	}
	if a.ParentItemID != nil {
		parent, err := m.DB.GetItem(ctx, m.Caller.Viewer, *a.ParentItemID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && parent.ProjectID != project.ID) {
			return m.Reject("item.parent_not_found")
		} else if err != nil {
			return err
		}
	}
	if a.AssigneeActorID != nil {
		if err := assigneeCheck(ctx, m, *a.AssigneeActorID, project, restricted); err != nil {
			return err
		}
	}

	number, err := m.Tx.TakeItemNumber(ctx, project.ID)
	if err != nil {
		return err
	}
	last, err := m.Tx.LastRank(ctx, project.ID)
	if err != nil {
		return err
	}
	r, err := rank.Between(last, "")
	if err != nil {
		return err
	}
	labels := slices.Sorted(slices.Values(a.LabelIDs))
	it := store.Item{
		ID: a.ItemID, ProjectID: project.ID, Number: number, Title: a.Title, BodyMD: a.BodyMD, StatusID: a.StatusID,
		Priority: a.Priority, AssigneeActorID: deref(a.AssigneeActorID), CycleID: deref(a.CycleID), ParentItemID: deref(a.ParentItemID),
		Rank: r, Confidential: a.Confidential, EmbargoUntil: a.EmbargoUntil, LabelIDs: labels,
		CreatedBy: m.Caller.Actor.ID, CreatedAt: m.Now, UpdatedAt: m.Now, Version: 1,
	}
	if err := m.Tx.InsertItem(ctx, it); err != nil {
		return err
	}
	return m.Emit(ctx, "item.created", itemSubject(it), itemCreatedPayload{Item: wire.FromItem(it)})
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func itemSubject(it store.Item) store.Subject {
	return store.Subject{Kind: "item", ID: it.ID, ProjectID: it.ProjectID}
}

type fieldChange struct {
	From any `json:"from"`
	To   any `json:"to"`
}

type itemUpdatedPayload struct {
	Changes map[string]fieldChange `json:"changes"`
	Version int64                  `json:"version"`
}

type setStatusArgs struct {
	ItemID   string `json:"item_id"`
	StatusID string `json:"status_id"`
}

// setStatus implements specs/mutations/setStatus.md.
func setStatus(ctx context.Context, m *Mutation) error {
	var a setStatusArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	if p, ok, err := m.Tx.StatusProject(ctx, a.StatusID); err != nil {
		return err
	} else if !ok || p != it.ProjectID {
		return m.Reject("status.not_in_project")
	}
	if err := checkConflict(ctx, m, it, "status_id", it.StatusID); err != nil {
		return err
	}
	if it.StatusID == a.StatusID {
		return nil
	}
	version, err := m.Tx.UpdateItem(ctx, it.ID, store.ItemChanges{StatusID: &a.StatusID}, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "item.updated", itemSubject(it), itemUpdatedPayload{
		Changes: map[string]fieldChange{"status_id": {From: it.StatusID, To: a.StatusID}}, Version: version,
	})
}

type assignArgs struct {
	ItemID          string  `json:"item_id"`
	AssigneeActorID *string `json:"assignee_actor_id"`
}

// assign implements specs/mutations/assign.md.
func assign(ctx context.Context, m *Mutation) error {
	var a assignArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	if err := checkConflict(ctx, m, it, "assignee_actor_id", wire.Nullable(it.AssigneeActorID)); err != nil {
		return err
	}
	if deref(a.AssigneeActorID) == it.AssigneeActorID {
		return nil
	}
	if a.AssigneeActorID != nil {
		project, err := m.DB.GetProject(ctx, m.Caller.Viewer, it.ProjectID)
		if err != nil {
			return err
		}
		restricted := it.Confidential || (it.EmbargoUntil != nil && it.EmbargoUntil.After(m.Now))
		if err := assigneeCheck(ctx, m, *a.AssigneeActorID, project, restricted); err != nil {
			return err
		}
	}
	version, err := m.Tx.UpdateItem(ctx, it.ID, store.ItemChanges{AssigneeActorID: &a.AssigneeActorID}, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "item.updated", itemSubject(it), itemUpdatedPayload{
		Changes: map[string]fieldChange{"assignee_actor_id": {From: wire.Nullable(it.AssigneeActorID), To: a.AssigneeActorID}}, Version: version,
	})
}
