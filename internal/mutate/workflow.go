package mutate

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// lockOpenManagedProject locks a project the caller may manage and
// rejects archived projects.
func lockOpenManagedProject(ctx context.Context, m *Mutation, id string) (store.Project, error) {
	p, err := lockManagedProject(ctx, m, id)
	if err != nil {
		return p, err
	}
	if p.ArchivedAt != nil {
		return p, Reject(http.StatusBadRequest, "project.archived")
	}
	return p, nil
}

// lockProjectOf locks the project of a status, label or cycle for
// management, reporting an invisible project as kind.not_found.
func lockProjectOf(ctx context.Context, m *Mutation, kind, projectID string) error {
	_, err := lockOpenManagedProject(ctx, m, projectID)
	var r *Rejection
	if errors.As(err, &r) && r.ReasonKey == "project.not_found" {
		return NotFound(kind)
	}
	return err
}

func statusSubject(s store.Status) store.Subject {
	return store.Subject{Kind: "status", ID: s.ID, ProjectID: s.ProjectID}
}

type changesPayload struct {
	Changes map[string]fieldChange `json:"changes"`
}

// versionedChanges is the payload of an update to a synced entity: its
// changes and the version it leaves.
type versionedChanges struct {
	Changes map[string]fieldChange `json:"changes"`
	Version int64                  `json:"version"`
}

// statusNameTaken reports whether another status of the list has name,
// compared case-insensitively.
func statusNameTaken(statuses []store.Status, name, exceptID string) bool {
	for _, s := range statuses {
		if s.ID != exceptID && s.Name != nil && strings.EqualFold(*s.Name, name) {
			return true
		}
	}
	return false
}

// placeStatus returns the statuses in their new order with id placed
// after anchor (first when anchor is ""). ok is false when anchor is not
// in the list.
func placeStatus(statuses []store.Status, id, anchor string) ([]string, bool) {
	order := make([]string, 0, len(statuses)+1)
	for _, s := range statuses {
		if s.ID != id {
			order = append(order, s.ID)
		}
	}
	at := 0
	if anchor != "" {
		i := slices.Index(order, anchor)
		if i < 0 {
			return nil, false
		}
		at = i + 1
	}
	return slices.Insert(order, at, id), true
}

// renumber writes positions 0..n-1 in order, emitting status.updated for
// every status other than skip whose position changes. It returns the new
// position of skip.
func renumber(ctx context.Context, m *Mutation, statuses []store.Status, order []string, skip string) (int, error) {
	byID := map[string]store.Status{}
	for _, s := range statuses {
		byID[s.ID] = s
	}
	newPos := 0
	for pos, id := range order {
		if id == skip {
			newPos = pos
			continue
		}
		s := byID[id]
		if s.Position == pos {
			continue
		}
		p := pos
		version, err := m.Tx.UpdateStatus(ctx, id, store.StatusChanges{Position: &p}, m.Now)
		if err != nil {
			return 0, err
		}
		if err := m.Emit(ctx, "status.updated", statusSubject(s), versionedChanges{Version: version,
			Changes: map[string]fieldChange{"position": {From: s.Position, To: pos}},
		}); err != nil {
			return 0, err
		}
	}
	return newPos, nil
}

type createStatusArgs struct {
	StatusID      string          `json:"status_id"`
	ProjectID     string          `json:"project_id"`
	Name          string          `json:"name"`
	Category      string          `json:"category"`
	AfterStatusID json.RawMessage `json:"after_status_id"`
	WIPLimit      *int            `json:"wip_limit"`
}

// createStatus implements specs/mutations/createStatus.md.
func createStatus(ctx context.Context, m *Mutation) error {
	var a createStatusArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	after, err := nullableID(a.AfterStatusID)
	if err != nil {
		return InvalidArg("/after_status_id")
	}
	name := domain.NormalizeText(a.Name)
	if !domain.TextLengthBetween(name, 1, 100) {
		return InvalidArg("/name")
	}
	p, err := lockOpenManagedProject(ctx, m, a.ProjectID)
	if err != nil {
		return err
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "statuses", a.StatusID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/status_id"}
	}
	statuses, err := m.Tx.ProjectStatuses(ctx, p.ID)
	if err != nil {
		return err
	}
	if statusNameTaken(statuses, name, "") {
		return m.Reject("status.name_taken")
	}
	anchor := ""
	switch {
	case after == nil && len(statuses) > 0:
		anchor = statuses[len(statuses)-1].ID
	case after != nil && *after != nil:
		anchor = **after
	}
	order, ok := placeStatus(statuses, a.StatusID, anchor)
	if !ok {
		return m.Reject("status.anchor_not_found")
	}
	pos, err := renumber(ctx, m, statuses, order, a.StatusID)
	if err != nil {
		return err
	}
	s := store.Status{ID: a.StatusID, ProjectID: p.ID, Name: &name, Category: a.Category, Position: pos, WIPLimit: a.WIPLimit, Version: 1}
	if err := m.Tx.InsertStatus(ctx, s, m.Now); err != nil {
		return err
	}
	return m.Emit(ctx, "status.created", statusSubject(s), struct {
		Status wire.Status `json:"status"`
	}{wire.FromStatus(s)})
}

type updateStatusArgs struct {
	StatusID string `json:"status_id"`
	Fields   struct {
		Name          *string         `json:"name"`
		Category      *string         `json:"category"`
		AfterStatusID json.RawMessage `json:"after_status_id"`
		WIPLimit      json.RawMessage `json:"wip_limit"`
	} `json:"fields"`
}

// lockStatus returns a status of a project the caller may manage, with
// all statuses of that project locked.
func lockStatus(ctx context.Context, m *Mutation, id string) (store.Status, []store.Status, error) {
	projectID, ok, err := m.Tx.StatusProject(ctx, id)
	if err != nil {
		return store.Status{}, nil, err
	}
	if !ok {
		return store.Status{}, nil, NotFound("status")
	}
	if err := lockProjectOf(ctx, m, "status", projectID); err != nil {
		return store.Status{}, nil, err
	}
	statuses, err := m.Tx.ProjectStatuses(ctx, projectID)
	if err != nil {
		return store.Status{}, nil, err
	}
	i := slices.IndexFunc(statuses, func(s store.Status) bool { return s.ID == id })
	if i < 0 {
		return store.Status{}, nil, NotFound("status")
	}
	return statuses[i], statuses, nil
}

// lastInCategory reports whether s is the only status of its category, for
// a category every project must keep.
func lastInCategory(statuses []store.Status, s store.Status) bool {
	if domain.OptionalStatusCategory(s.Category) {
		return false
	}
	for _, o := range statuses {
		if o.ID != s.ID && o.Category == s.Category {
			return false
		}
	}
	return true
}

// updateStatus implements specs/mutations/updateStatus.md.
func updateStatus(ctx context.Context, m *Mutation) error {
	var a updateStatusArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	after, err := nullableID(a.Fields.AfterStatusID)
	if err != nil {
		return InvalidArg("/fields/after_status_id")
	}
	s, statuses, err := lockStatus(ctx, m, a.StatusID)
	if err != nil {
		return err
	}
	var c store.StatusChanges
	changes := map[string]fieldChange{}
	if n := a.Fields.Name; n != nil {
		name := domain.NormalizeText(*n)
		if !domain.TextLengthBetween(name, 1, 100) {
			return InvalidArg("/fields/name")
		}
		if statusNameTaken(statuses, name, s.ID) {
			return m.Reject("status.name_taken")
		}
		if s.Name == nil || *s.Name != name {
			c.Name = &name
			changes["name"] = fieldChange{From: s.Name, To: name}
			if s.NameKey != nil {
				changes["name_key"] = fieldChange{From: *s.NameKey, To: nil}
			}
		}
	}
	if cat := a.Fields.Category; cat != nil && *cat != s.Category {
		if lastInCategory(statuses, s) {
			return m.Reject("status.last_in_category")
		}
		c.Category = cat
		changes["category"] = fieldChange{From: s.Category, To: *cat}
	}
	if raw := a.Fields.WIPLimit; raw != nil {
		var limit *int
		if err := json.Unmarshal(raw, &limit); err != nil {
			return InvalidArg("/fields/wip_limit")
		}
		if !sameLimit(limit, s.WIPLimit) {
			c.WIPLimit = &limit
			changes["wip_limit"] = fieldChange{From: s.WIPLimit, To: limit}
		}
	}
	if after != nil {
		anchor := ""
		if *after != nil {
			anchor = **after
		}
		if anchor == s.ID {
			return m.Reject("status.anchor_not_found")
		}
		order, ok := placeStatus(statuses, s.ID, anchor)
		if !ok {
			return m.Reject("status.anchor_not_found")
		}
		pos, err := renumber(ctx, m, statuses, order, s.ID)
		if err != nil {
			return err
		}
		if pos != s.Position {
			c.Position = &pos
			changes["position"] = fieldChange{From: s.Position, To: pos}
		}
	}
	if len(changes) == 0 {
		return nil
	}
	version, err := m.Tx.UpdateStatus(ctx, s.ID, c, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "status.updated", statusSubject(s), versionedChanges{Changes: changes, Version: version})
}

type deleteStatusArgs struct {
	StatusID            string `json:"status_id"`
	ReplacementStatusID string `json:"replacement_status_id"`
}

// deleteStatus implements specs/mutations/deleteStatus.md.
func deleteStatus(ctx context.Context, m *Mutation) error {
	var a deleteStatusArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	s, statuses, err := lockStatus(ctx, m, a.StatusID)
	if err != nil {
		return err
	}
	if lastInCategory(statuses, s) {
		return m.Reject("status.last_in_category")
	}
	replacement := ""
	for _, cat := range []string{s.Category, domain.StandInCategory(s.Category)} {
		for _, o := range statuses {
			if a.ReplacementStatusID != "" && o.ID == a.ReplacementStatusID && o.ID != s.ID {
				replacement = o.ID
			}
			if a.ReplacementStatusID == "" && replacement == "" && o.ID != s.ID && o.Category == cat {
				replacement = o.ID
			}
		}
	}
	if replacement == "" {
		return m.Reject("status.not_in_project")
	}
	items, err := m.Tx.ItemsWithStatus(ctx, s.ID)
	if err != nil {
		return err
	}
	for _, id := range items {
		version, err := m.Tx.UpdateItem(ctx, id, store.ItemChanges{StatusID: &replacement, KeepStatusChangedAt: true}, m.Now)
		if err != nil {
			return err
		}
		if err := m.Emit(ctx, "item.updated", store.Subject{Kind: "item", ID: id, ProjectID: s.ProjectID}, itemUpdatedPayload{
			Changes: map[string]fieldChange{"status_id": {From: s.ID, To: replacement}}, Version: version,
		}); err != nil {
			return err
		}
	}
	// The other statuses keep their positions; only their order matters.
	if err := m.Tx.DeleteStatus(ctx, s.ID); err != nil {
		return err
	}
	return m.Emit(ctx, "status.deleted", statusSubject(s), struct {
		ReplacementStatusID string `json:"replacement_status_id"`
	}{replacement})
}

func labelSubject(l store.Label) store.Subject {
	return store.Subject{Kind: "label", ID: l.ID, ProjectID: l.ProjectID}
}

type createLabelArgs struct {
	LabelID       string  `json:"label_id"`
	ProjectID     string  `json:"project_id"`
	Name          string  `json:"name"`
	Color         string  `json:"color"`
	Description   string  `json:"description"`
	ParentLabelID *string `json:"parent_label_id"`
}

// checkLabelParent checks that parent can be the group of label: a
// top-level label of the same project that no item carries. label is
// empty for a new label.
func checkLabelParent(ctx context.Context, m *Mutation, projectID, label, parent string) error {
	if parent == label {
		return m.Reject("label.parent_invalid")
	}
	p, err := m.Tx.LockLabel(ctx, parent)
	if errors.Is(err, store.ErrNotFound) {
		return m.Reject("label.not_found")
	} else if err != nil {
		return err
	}
	if p.ProjectID != projectID || p.ParentLabelID != nil {
		return m.Reject("label.parent_invalid")
	}
	if _, applied, err := m.Tx.LabelGroupUse(ctx, parent); err != nil {
		return err
	} else if applied {
		return m.Reject("label.parent_invalid")
	}
	if label == "" {
		return nil
	}
	if hasChildren, _, err := m.Tx.LabelGroupUse(ctx, label); err != nil {
		return err
	} else if hasChildren {
		return m.Reject("label.parent_invalid")
	}
	return nil
}

// labelDescription normalizes a label description and checks its length.
func labelDescription(s, at string) (string, error) {
	s = domain.NormalizeText(s)
	if !domain.TextLengthBetween(s, 0, 500) {
		return "", InvalidArg(at)
	}
	return s, nil
}

// createLabel implements specs/mutations/createLabel.md.
func createLabel(ctx context.Context, m *Mutation) error {
	var a createLabelArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	name := domain.NormalizeText(a.Name)
	if !domain.TextLengthBetween(name, 1, 50) {
		return InvalidArg("/name")
	}
	description, err := labelDescription(a.Description, "/description")
	if err != nil {
		return err
	}
	p, err := lockOpenManagedProject(ctx, m, a.ProjectID)
	if err != nil {
		return err
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "labels", a.LabelID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/label_id"}
	}
	if taken, err := m.Tx.LabelNameTaken(ctx, p.ID, name, ""); err != nil {
		return err
	} else if taken {
		return m.Reject("label.name_taken")
	}
	if a.ParentLabelID != nil {
		if err := checkLabelParent(ctx, m, p.ID, "", *a.ParentLabelID); err != nil {
			return err
		}
	}
	l := store.Label{ID: a.LabelID, ProjectID: p.ID, Name: name, ColorToken: a.Color, Description: description, ParentLabelID: a.ParentLabelID, Version: 1}
	if err := m.Tx.InsertLabel(ctx, l, m.Now); err != nil {
		return err
	}
	return m.Emit(ctx, "label.created", labelSubject(l), struct {
		Label wire.Label `json:"label"`
	}{wire.FromLabel(l)})
}

// lockManagedLabel locks a label of a project the caller may manage.
func lockManagedLabel(ctx context.Context, m *Mutation, id string) (store.Label, error) {
	l, err := m.Tx.LockLabel(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return l, NotFound("label")
	} else if err != nil {
		return l, err
	}
	return l, lockProjectOf(ctx, m, "label", l.ProjectID)
}

type updateLabelArgs struct {
	LabelID string `json:"label_id"`
	Fields  struct {
		Name          *string         `json:"name"`
		Color         *string         `json:"color"`
		Description   *string         `json:"description"`
		ParentLabelID json.RawMessage `json:"parent_label_id"`
	} `json:"fields"`
}

// updateLabel implements specs/mutations/updateLabel.md.
func updateLabel(ctx context.Context, m *Mutation) error {
	var a updateLabelArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	l, err := lockManagedLabel(ctx, m, a.LabelID)
	if err != nil {
		return err
	}
	changes := map[string]fieldChange{}
	var name, color *string
	if n := a.Fields.Name; n != nil {
		v := domain.NormalizeText(*n)
		if !domain.TextLengthBetween(v, 1, 50) {
			return InvalidArg("/fields/name")
		}
		if v != l.Name {
			if taken, err := m.Tx.LabelNameTaken(ctx, l.ProjectID, v, l.ID); err != nil {
				return err
			} else if taken {
				return m.Reject("label.name_taken")
			}
			name, changes["name"] = &v, fieldChange{From: l.Name, To: v}
		}
	}
	if c := a.Fields.Color; c != nil && *c != l.ColorToken {
		color, changes["color"] = c, fieldChange{From: l.ColorToken, To: *c}
	}
	var description *string
	if d := a.Fields.Description; d != nil {
		v, err := labelDescription(*d, "/fields/description")
		if err != nil {
			return err
		}
		if v != l.Description {
			description, changes["description"] = &v, fieldChange{From: l.Description, To: v}
		}
	}
	parent, err := nullableID(a.Fields.ParentLabelID)
	if err != nil {
		return InvalidArg("/fields/parent_label_id")
	}
	if parent != nil && !sameID(*parent, l.ParentLabelID) {
		if *parent != nil {
			if err := checkLabelParent(ctx, m, l.ProjectID, l.ID, **parent); err != nil {
				return err
			}
		}
		changes["parent_label_id"] = fieldChange{From: l.ParentLabelID, To: *parent}
	} else {
		parent = nil
	}
	if len(changes) == 0 {
		return nil
	}
	var version int64
	if name != nil || color != nil || description != nil {
		if version, err = m.Tx.UpdateLabel(ctx, l.ID, name, color, description, m.Now); err != nil {
			return err
		}
	}
	if parent != nil {
		if version, err = m.Tx.SetLabelParent(ctx, l.ID, *parent, m.Now); err != nil {
			return err
		}
	}
	return m.Emit(ctx, "label.updated", labelSubject(l), versionedChanges{Changes: changes, Version: version})
}

type deleteByIDArgs struct {
	LabelID string `json:"label_id"`
	CycleID string `json:"cycle_id"`
}

// deleteLabel implements specs/mutations/deleteLabel.md.
func deleteLabel(ctx context.Context, m *Mutation) error {
	var a deleteByIDArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	l, err := lockManagedLabel(ctx, m, a.LabelID)
	var r *Rejection
	if errors.As(err, &r) && r.ReasonKey == "label.not_found" {
		if deleted, err := m.Tx.WasDeleted(ctx, "label", a.LabelID); err != nil || deleted {
			return err
		}
	}
	if err != nil {
		return err
	}
	if hasChildren, _, err := m.Tx.LabelGroupUse(ctx, l.ID); err != nil {
		return err
	} else if hasChildren {
		return m.Reject("label.group_not_empty")
	}
	if err := m.Tx.DeleteLabel(ctx, l.ID); err != nil {
		return err
	}
	return m.Emit(ctx, "label.deleted", labelSubject(l), struct{}{})
}

func cycleSubject(c store.Cycle) store.Subject {
	return store.Subject{Kind: "cycle", ID: c.ID, ProjectID: c.ProjectID}
}

type createCycleArgs struct {
	CycleID   string `json:"cycle_id"`
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
	StartsOn  string `json:"starts_on"`
	EndsOn    string `json:"ends_on"`
	Goal      string `json:"goal"`
}

// cycleGoal normalizes a cycle goal and checks its length.
func cycleGoal(s, at string) (string, error) {
	s = domain.NormalizeText(s)
	if !domain.TextLengthBetween(s, 0, 500) {
		return "", InvalidArg(at)
	}
	return s, nil
}

func parseDate(s, pointer string) (time.Time, error) {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return time.Time{}, InvalidArg(pointer)
	}
	return d, nil
}

// createCycle implements specs/mutations/createCycle.md.
func createCycle(ctx context.Context, m *Mutation) error {
	var a createCycleArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	name := domain.NormalizeText(a.Name)
	if !domain.TextLengthBetween(name, 1, 100) {
		return InvalidArg("/name")
	}
	starts, err := parseDate(a.StartsOn, "/starts_on")
	if err != nil {
		return err
	}
	ends, err := parseDate(a.EndsOn, "/ends_on")
	if err != nil {
		return err
	}
	goal, err := cycleGoal(a.Goal, "/goal")
	if err != nil {
		return err
	}
	p, err := lockOpenManagedProject(ctx, m, a.ProjectID)
	if err != nil {
		return err
	}
	if ends.Before(starts) {
		return m.Reject("cycle.dates_invalid")
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "cycles", a.CycleID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/cycle_id"}
	}
	c := store.Cycle{ID: a.CycleID, ProjectID: p.ID, Name: name, StartsOn: starts, EndsOn: ends, Goal: goal, Version: 1}
	if err := m.Tx.InsertCycle(ctx, c, m.Now); err != nil {
		return err
	}
	return m.Emit(ctx, "cycle.created", cycleSubject(c), struct {
		Cycle wire.Cycle `json:"cycle"`
	}{wire.FromCycle(c)})
}

// lockManagedCycle locks a cycle of a project the caller may manage.
func lockManagedCycle(ctx context.Context, m *Mutation, id string) (store.Cycle, error) {
	c, err := m.Tx.LockCycle(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return c, NotFound("cycle")
	} else if err != nil {
		return c, err
	}
	return c, lockProjectOf(ctx, m, "cycle", c.ProjectID)
}

type updateCycleArgs struct {
	CycleID string `json:"cycle_id"`
	Fields  struct {
		Name     *string `json:"name"`
		StartsOn *string `json:"starts_on"`
		EndsOn   *string `json:"ends_on"`
		Goal     *string `json:"goal"`
	} `json:"fields"`
}

// updateCycle implements specs/mutations/updateCycle.md.
func updateCycle(ctx context.Context, m *Mutation) error {
	var a updateCycleArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	c, err := lockManagedCycle(ctx, m, a.CycleID)
	if err != nil {
		return err
	}
	next := c
	changes := map[string]fieldChange{}
	if n := a.Fields.Name; n != nil {
		next.Name = domain.NormalizeText(*n)
		if !domain.TextLengthBetween(next.Name, 1, 100) {
			return InvalidArg("/fields/name")
		}
		if next.Name != c.Name {
			changes["name"] = fieldChange{From: c.Name, To: next.Name}
		}
	}
	if g := a.Fields.Goal; g != nil {
		if next.Goal, err = cycleGoal(*g, "/fields/goal"); err != nil {
			return err
		}
		if next.Goal != c.Goal {
			changes["goal"] = fieldChange{From: c.Goal, To: next.Goal}
		}
	}
	for _, f := range []struct {
		value   *string
		pointer string
		field   string
		cur     time.Time
		set     *time.Time
	}{
		{a.Fields.StartsOn, "/fields/starts_on", "starts_on", c.StartsOn, &next.StartsOn},
		{a.Fields.EndsOn, "/fields/ends_on", "ends_on", c.EndsOn, &next.EndsOn},
	} {
		if f.value == nil {
			continue
		}
		d, err := parseDate(*f.value, f.pointer)
		if err != nil {
			return err
		}
		*f.set = d
		if !d.Equal(f.cur) {
			changes[f.field] = fieldChange{From: f.cur.Format(time.DateOnly), To: d.Format(time.DateOnly)}
		}
	}
	if next.EndsOn.Before(next.StartsOn) {
		return m.Reject("cycle.dates_invalid")
	}
	if len(changes) == 0 {
		return nil
	}
	version, err := m.Tx.UpdateCycle(ctx, next, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "cycle.updated", cycleSubject(c), versionedChanges{Changes: changes, Version: version})
}

// deleteCycle implements specs/mutations/deleteCycle.md.
func deleteCycle(ctx context.Context, m *Mutation) error {
	var a deleteByIDArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	c, err := lockManagedCycle(ctx, m, a.CycleID)
	var r *Rejection
	if errors.As(err, &r) && r.ReasonKey == "cycle.not_found" {
		if deleted, err := m.Tx.WasDeleted(ctx, "cycle", a.CycleID); err != nil || deleted {
			return err
		}
	}
	if err != nil {
		return err
	}
	if err := m.Tx.DeleteCycle(ctx, c.ID); err != nil {
		return err
	}
	return m.Emit(ctx, "cycle.deleted", cycleSubject(c), struct{}{})
}

// sameLimit reports whether two status limits are equal, nil meaning none.
func sameLimit(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
