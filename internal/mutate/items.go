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
	ReleaseID       *string    `json:"release_id"`
	StartOn         *string    `json:"start_on"`
	DueOn           *string    `json:"due_on"`
	Estimate        *int       `json:"estimate"`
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
var guestMayWrite = map[string]bool{"addComment": true, "editComment": true, "deleteComment": true, "addReaction": true, "removeReaction": true,
	"resolveComment": true, "unresolveComment": true}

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
	conflict := &Conflict{SubjectID: it.ID, Current: map[string]any{}}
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
	if errors.Is(err, store.ErrNotFound) || (err == nil && a.Status != "active") {
		return m.Reject("assignee.not_member")
	}
	if err != nil {
		return err
	}
	sees, err := assigneeSees(ctx, m, a, project.ID, restricted)
	if errors.Is(err, store.ErrNotFound) {
		return m.Reject("assignee.not_member")
	}
	if err != nil {
		return err
	}
	if !sees {
		return m.Reject("assignee.cannot_see_item")
	}
	return nil
}

// assigneeSees reports whether a, as an assignee, could see an item of
// projectID. Being assigned gives explicit access to a restricted item, so
// the assignee needs to see the project and, for a restricted item, to be
// allowed confidential items at all. It returns store.ErrNotFound when a
// is not a member of the workspace.
func assigneeSees(ctx context.Context, m *Mutation, a store.Actor, projectID string, restricted bool) (bool, error) {
	role, err := m.RoleOf(ctx, a)
	if err != nil {
		return false, err
	}
	v := store.Viewer{ActorID: a.ID, PrincipalID: a.ID, Role: role, AllScopes: a.Kind == "human", Now: m.Now}
	if a.Kind != "human" {
		// Agents and apps see what their granted scopes allow.
		if v.Scopes, err = m.DB.GrantedScopes(ctx, a.ID); err != nil {
			return false, err
		}
	}
	if _, err := m.DB.GetProject(ctx, v, projectID); errors.Is(err, store.ErrNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return !restricted || v.ConfidentialRead(), nil
}

// assigneeLosesAccess reports whether it's assignee could no longer see it
// once it is in projectID with the given restriction. An item without an
// assignee, or whose assignee is disabled or no longer a member, is left
// as it is.
func assigneeLosesAccess(ctx context.Context, m *Mutation, it store.Item, projectID string, restricted bool) (bool, error) {
	if it.AssigneeActorID == "" {
		return false, nil
	}
	a, err := m.DB.GetActor(ctx, it.AssigneeActorID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && a.Status != "active") {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	sees, err := assigneeSees(ctx, m, a, projectID, restricted)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return !sees && err == nil, err
}

// unassign clears the item's assignee and returns the new version.
func unassign(ctx context.Context, m *Mutation, id string) (int64, error) {
	var none *string
	return m.Tx.UpdateItem(ctx, id, store.ItemChanges{AssigneeActorID: &none}, m.Now)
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
	startOn, err := parseOptionalDate(a.StartOn)
	if err != nil {
		return InvalidArg("/start_on")
	}
	dueOn, err := parseOptionalDate(a.DueOn)
	if err != nil {
		return InvalidArg("/due_on")
	}
	if a.Estimate != nil && (*a.Estimate < 0 || *a.Estimate > maxEstimate) {
		return InvalidArg("/estimate")
	}
	project, err := lockOpenProject(ctx, m, a.ProjectID)
	if err != nil {
		return err
	}
	if err := checkEstimateScale(ctx, m, project.ID, a.Estimate); err != nil {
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
	if err := checkLabelGroups(ctx, m, slices.Compact(slices.Sorted(slices.Values(a.LabelIDs)))); err != nil {
		return err
	}
	if a.CycleID != nil {
		if p, ok, err := m.Tx.ProjectOfEntity(ctx, "cycles", *a.CycleID); err != nil {
			return err
		} else if !ok || p != project.ID {
			return m.Reject("cycle.not_in_project")
		}
	}
	if a.ReleaseID != nil {
		if p, ok, err := m.Tx.ProjectOfEntity(ctx, "releases", *a.ReleaseID); err != nil {
			return err
		} else if !ok || p != project.ID {
			return m.Reject("release.not_in_project")
		}
	}
	if !domain.DatesInOrder(startOn, dueOn) {
		return m.Reject("item.due_before_start")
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
		Priority: a.Priority, AssigneeActorID: deref(a.AssigneeActorID), CycleID: deref(a.CycleID), ReleaseID: deref(a.ReleaseID), ParentItemID: deref(a.ParentItemID),
		StartOn: startOn, DueOn: dueOn, Estimate: a.Estimate, Rank: r, Confidential: a.Confidential, EmbargoUntil: a.EmbargoUntil, LabelIDs: labels,
		CreatedBy: m.Caller.Actor.ID, CreatedAt: m.Now, UpdatedAt: m.Now, StatusChangedAt: m.Now, Version: 1,
	}
	if err := m.Tx.InsertItem(ctx, it); err != nil {
		return err
	}
	return m.Emit(ctx, "item.created", itemSubject(it), itemCreatedPayload{Item: wire.FromItem(it)})
}

// maxEstimate is the largest estimate an item may have (Item.estimate).
const maxEstimate = 1000

// parseOptionalDate parses an optional YYYY-MM-DD day.
func parseOptionalDate(s *string) (*time.Time, error) {
	if s == nil {
		return nil, nil
	}
	d, err := time.Parse(time.DateOnly, *s)
	if err != nil {
		return nil, err
	}
	return &d, nil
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

// statusChangedAt is the status_changed_at change that goes with every
// change of an item's status: the item enters its new status at now.
func statusChangedAt(it store.Item, now time.Time) fieldChange {
	return fieldChange{From: it.StatusChangedAt.UTC(), To: now.UTC()}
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
	closes, err := recurOnClose(ctx, m, it, a.StatusID)
	if err != nil {
		return err
	}
	c := store.ItemChanges{StatusID: &a.StatusID}
	changes := map[string]fieldChange{
		"status_id":         {From: it.StatusID, To: a.StatusID},
		"status_changed_at": statusChangedAt(it, m.Now),
	}
	if closes {
		// The recurrence moves to the next occurrence.
		var none *store.Recurrence
		c.Recurrence, changes["recurrence"] = &none, fieldChange{From: it.Recurrence, To: none}
	}
	version, err := m.Tx.UpdateItem(ctx, it.ID, c, m.Now)
	if err != nil {
		return err
	}
	if err := m.Emit(ctx, "item.updated", itemSubject(it), itemUpdatedPayload{Changes: changes, Version: version}); err != nil {
		return err
	}
	if closes {
		return createNextOccurrence(ctx, m, it)
	}
	return nil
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

// checkEstimateScale rejects an estimate that is not a value of the
// project's estimate scale (specs/data-model.md, Estimates). A nil
// estimate always fits.
func checkEstimateScale(ctx context.Context, m *Mutation, projectID string, estimate *int) error {
	if estimate == nil {
		return nil
	}
	scale, err := m.Tx.ProjectEstimateScale(ctx, projectID)
	if err != nil {
		return err
	}
	if !domain.EstimateFits(scale, *estimate) {
		return m.Reject("item.estimate_not_in_scale")
	}
	return nil
}
