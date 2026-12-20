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

// maxItemTemplates is how many templates a project may have
// (specs/item-templates.md).
const maxItemTemplates = 100

func itemTemplateSubject(t store.ItemTemplate) store.Subject {
	return store.Subject{Kind: "item_template", ID: t.ID, ProjectID: t.ProjectID}
}

// checkTemplateText normalises a template's name, title and body and
// reports the pointer of the first one out of bounds, under prefix.
func checkTemplateText(name, title, body *string, prefix string) error {
	if name != nil {
		*name = domain.NormalizeText(*name)
		if !domain.TextLengthBetween(*name, 1, 100) {
			return InvalidArg(prefix + "/name")
		}
	}
	if title != nil {
		*title = domain.NormalizeText(*title)
		if !domain.TextLengthBetween(*title, 0, 500) {
			return InvalidArg(prefix + "/title")
		}
	}
	if body != nil {
		*body = domain.NormalizeMarkdown(*body)
		if !domain.TextLengthBetween(*body, 0, 100000) {
			return InvalidArg(prefix + "/body_md")
		}
	}
	return nil
}

// checkTemplateLabels checks that every label belongs to the project and
// returns them sorted without duplicates.
func checkTemplateLabels(ctx context.Context, m *Mutation, projectID string, ids []string) ([]string, error) {
	out := slices.Compact(slices.Sorted(slices.Values(ids)))
	for _, l := range out {
		if p, ok, err := m.Tx.ProjectOfEntity(ctx, "labels", l); err != nil {
			return nil, err
		} else if !ok || p != projectID {
			return nil, m.Reject("label.not_in_project")
		}
	}
	if err := checkLabelGroups(ctx, m, out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// checkLabelGroups rejects a set of labels an item can't carry together:
// a label group, or two labels of the same group (specs/data-model.md).
func checkLabelGroups(ctx context.Context, m *Mutation, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	parents, groups, err := m.Tx.LabelParents(ctx, ids)
	if err != nil {
		return err
	}
	if len(groups) > 0 {
		return m.Reject("label.is_group")
	}
	seen := map[string]bool{}
	for _, parent := range parents {
		if seen[parent] {
			return m.Reject("label.group_conflict")
		}
		seen[parent] = true
	}
	return nil
}

type createItemTemplateArgs struct {
	ItemTemplateID string   `json:"item_template_id"`
	ProjectID      string   `json:"project_id"`
	Name           string   `json:"name"`
	Title          string   `json:"title"`
	BodyMD         string   `json:"body_md"`
	Priority       int      `json:"priority"`
	Estimate       *int     `json:"estimate"`
	StatusID       *string  `json:"status_id"`
	AssigneeID     *string  `json:"assignee_actor_id"`
	LabelIDs       []string `json:"label_ids"`
}

// checkTemplateAssignee checks that a template's assignee, if any, could
// be assigned an item of the project: an active member who can see it.
// createItem checks again, so a template whose assignee later loses
// access no longer assigns them.
func checkTemplateAssignee(ctx context.Context, m *Mutation, projectID string, id *string) error {
	if id == nil {
		return nil
	}
	return assigneeCheck(ctx, m, *id, store.Project{ID: projectID}, false)
}

// checkTemplateStatus checks that a template's status, if any, belongs to
// the project.
func checkTemplateStatus(ctx context.Context, m *Mutation, projectID string, id *string) error {
	if id == nil {
		return nil
	}
	if p, ok, err := m.Tx.StatusProject(ctx, *id); err != nil {
		return err
	} else if !ok || p != projectID {
		return m.Reject("status.not_in_project")
	}
	return nil
}

// createItemTemplate implements specs/mutations/createItemTemplate.md.
func createItemTemplate(ctx context.Context, m *Mutation) error {
	var a createItemTemplateArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if err := checkTemplateText(&a.Name, &a.Title, &a.BodyMD, ""); err != nil {
		return err
	}
	if a.Estimate != nil && (*a.Estimate < 0 || *a.Estimate > maxEstimate) {
		return InvalidArg("/estimate")
	}
	p, err := lockOpenManagedProject(ctx, m, a.ProjectID)
	if err != nil {
		return err
	}
	if err := checkEstimateScale(ctx, m, p.ID, a.Estimate); err != nil {
		return err
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "item_templates", a.ItemTemplateID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/item_template_id"}
	}
	if taken, err := m.Tx.ItemTemplateNameTaken(ctx, p.ID, a.Name, ""); err != nil {
		return err
	} else if taken {
		return m.Reject("item_template.name_taken")
	}
	if n, err := m.Tx.CountItemTemplates(ctx, p.ID); err != nil {
		return err
	} else if n >= maxItemTemplates {
		return m.Reject("item_template.limit_reached")
	}
	labels, err := checkTemplateLabels(ctx, m, p.ID, a.LabelIDs)
	if err != nil {
		return err
	}
	if err := checkTemplateStatus(ctx, m, p.ID, a.StatusID); err != nil {
		return err
	}
	if err := checkTemplateAssignee(ctx, m, p.ID, a.AssigneeID); err != nil {
		return err
	}
	t := store.ItemTemplate{ID: a.ItemTemplateID, ProjectID: p.ID, Name: a.Name, Title: a.Title, BodyMD: a.BodyMD, Priority: a.Priority,
		Estimate: a.Estimate, StatusID: a.StatusID, AssigneeActorID: a.AssigneeID, LabelIDs: labels, CreatedAt: m.Now, UpdatedAt: m.Now, Version: 1}
	if err := m.Tx.InsertItemTemplate(ctx, t); err != nil {
		return err
	}
	return m.Emit(ctx, "item_template.created", itemTemplateSubject(t), struct {
		ItemTemplate wire.ItemTemplate `json:"item_template"`
	}{wire.FromItemTemplate(t)})
}

// lockManagedItemTemplate locks a template of a project the caller may
// manage.
func lockManagedItemTemplate(ctx context.Context, m *Mutation, id string) (store.ItemTemplate, error) {
	t, err := m.Tx.LockItemTemplate(ctx, m.Caller.Viewer, id)
	if errors.Is(err, store.ErrNotFound) {
		return t, NotFound("item_template")
	} else if err != nil {
		return t, err
	}
	return t, lockProjectOf(ctx, m, "item_template", t.ProjectID)
}

type updateItemTemplateArgs struct {
	ItemTemplateID string `json:"item_template_id"`
	Fields         struct {
		Name     *string         `json:"name"`
		Title    *string         `json:"title"`
		BodyMD   *string         `json:"body_md"`
		Priority *int            `json:"priority"`
		Estimate json.RawMessage `json:"estimate"`
		StatusID json.RawMessage `json:"status_id"`
		Assignee json.RawMessage `json:"assignee_actor_id"`
		LabelIDs *[]string       `json:"label_ids"`
	} `json:"fields"`
}

// updateItemTemplate implements specs/mutations/updateItemTemplate.md.
func updateItemTemplate(ctx context.Context, m *Mutation) error {
	var a updateItemTemplateArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	f := a.Fields
	if err := checkTemplateText(f.Name, f.Title, f.BodyMD, "/fields"); err != nil {
		return err
	}
	estimate, err := nullableEstimate(f.Estimate)
	if err != nil {
		return InvalidArg("/fields/estimate")
	}
	status, err := nullableID(f.StatusID)
	if err != nil {
		return InvalidArg("/fields/status_id")
	}
	assignee, err := nullableID(f.Assignee)
	if err != nil {
		return InvalidArg("/fields/assignee_actor_id")
	}
	was, err := lockManagedItemTemplate(ctx, m, a.ItemTemplateID)
	if err != nil {
		return err
	}
	next := was
	changes := map[string]fieldChange{}
	if f.Name != nil && *f.Name != was.Name {
		if taken, err := m.Tx.ItemTemplateNameTaken(ctx, was.ProjectID, *f.Name, was.ID); err != nil {
			return err
		} else if taken {
			return m.Reject("item_template.name_taken")
		}
		next.Name, changes["name"] = *f.Name, fieldChange{From: was.Name, To: *f.Name}
	}
	if f.Title != nil && *f.Title != was.Title {
		next.Title, changes["title"] = *f.Title, fieldChange{From: was.Title, To: *f.Title}
	}
	if f.BodyMD != nil && *f.BodyMD != was.BodyMD {
		next.BodyMD, changes["body_md"] = *f.BodyMD, fieldChange{From: was.BodyMD, To: *f.BodyMD}
	}
	if f.Priority != nil && *f.Priority != was.Priority {
		next.Priority, changes["priority"] = *f.Priority, fieldChange{From: was.Priority, To: *f.Priority}
	}
	if estimate != nil && !sameInt(*estimate, was.Estimate) {
		if err := checkEstimateScale(ctx, m, was.ProjectID, *estimate); err != nil {
			return err
		}
		next.Estimate, changes["estimate"] = *estimate, fieldChange{From: was.Estimate, To: *estimate}
	}
	if status != nil && !sameID(*status, was.StatusID) {
		if err := checkTemplateStatus(ctx, m, was.ProjectID, *status); err != nil {
			return err
		}
		next.StatusID, changes["status_id"] = *status, fieldChange{From: was.StatusID, To: *status}
	}
	if assignee != nil && !sameID(*assignee, was.AssigneeActorID) {
		if err := checkTemplateAssignee(ctx, m, was.ProjectID, *assignee); err != nil {
			return err
		}
		next.AssigneeActorID, changes["assignee_actor_id"] = *assignee, fieldChange{From: was.AssigneeActorID, To: *assignee}
	}
	if f.LabelIDs != nil {
		labels, err := checkTemplateLabels(ctx, m, was.ProjectID, *f.LabelIDs)
		if err != nil {
			return err
		}
		before := was.LabelIDs
		if before == nil {
			before = []string{}
		}
		if !slices.Equal(labels, before) {
			next.LabelIDs, changes["label_ids"] = labels, fieldChange{From: before, To: labels}
		}
	}
	if len(changes) == 0 {
		return nil
	}
	version, err := m.Tx.UpdateItemTemplate(ctx, next, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "item_template.updated", itemTemplateSubject(was), versionedChanges{Changes: changes, Version: version})
}

// deleteItemTemplate implements specs/mutations/deleteItemTemplate.md.
func deleteItemTemplate(ctx context.Context, m *Mutation) error {
	var a struct {
		ItemTemplateID string `json:"item_template_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	t, err := lockManagedItemTemplate(ctx, m, a.ItemTemplateID)
	var r *Rejection
	if errors.As(err, &r) && r.ReasonKey == "item_template.not_found" {
		// Deleting again is applied without an event.
		if deleted, err := m.Tx.WasDeleted(ctx, "item_template", a.ItemTemplateID); err != nil || deleted {
			return err
		}
	}
	if err != nil {
		return err
	}
	if err := m.Tx.DeleteItemTemplate(ctx, t.ID); err != nil {
		return err
	}
	return m.Emit(ctx, "item_template.deleted", itemTemplateSubject(t), struct{}{})
}
