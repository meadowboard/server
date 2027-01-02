package mutate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/domain/automation"
	"github.com/meadowboard/server/internal/domain/filter"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// automationsAgent is the built-in agent that runs a person's automations
// (specs/automations.md, Who it runs for).
var automationsAgent = BuiltinAgentSpec{Kind: "automations", AutonomyLevel: "auto",
	GrantedScopes: []string{"comments:read", "comments:write", "items:read", "items:write"}}

func automationSubject(a store.Automation) store.Subject {
	s := store.Subject{Kind: "automation", ID: a.ID}
	if a.ProjectID != nil {
		s.ProjectID = *a.ProjectID
	}
	return s
}

// sampleID stands in for the placeholders when an action's args are
// checked against its mutation's schema.
const sampleID = "00000000-0000-7000-8000-000000000000"

// mayManageAutomations checks that the caller and the person applying
// the mutation are workspace owners or admins, and that the person is a
// human with a session, who can own an Automations agent.
func mayManageAutomations(m *Mutation) error {
	for _, c := range []Caller{m.Caller, m.Applier()} {
		if role := c.Viewer.Role; role != "owner" && role != "admin" {
			return Reject(http.StatusForbidden, "permission.denied")
		}
	}
	if a := m.Applier(); a.Actor.Kind != "human" || !a.Viewer.AllScopes {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	return nil
}

// checkTrigger validates a trigger at pointer.
func checkTrigger(t store.AutomationTrigger, pointer string) error {
	if t.Changed != nil && (t.Event != automation.EventItemUpdated || !automation.ValidChanged(*t.Changed)) {
		return InvalidArg(pointer + "/changed")
	}
	if len(t.Filter) > 0 && string(t.Filter) != "null" {
		epoch := time.Unix(0, 0).UTC()
		_, err := filter.Parse(t.Filter, filter.Moment{Today: epoch, Now: epoch, Me: sampleID})
		var invalid *filter.Error
		if errors.As(err, &invalid) {
			return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "filter.invalid", Detail: pointer + "/filter" + invalid.Pointer}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// checkActions validates an automation's actions for its scope
// (specs/automations.md, Actions). pointer is where the actions are in
// the args.
func checkActions(ctx context.Context, m *Mutation, projectID *string, raw json.RawMessage, pointer string) error {
	var actions []automation.Action
	if err := json.Unmarshal(raw, &actions); err != nil || len(actions) == 0 || len(actions) > automation.MaxActions {
		return InvalidArg(pointer)
	}
	for i, a := range actions {
		at := pointer + "/" + strconv.Itoa(i)
		invalid := &Rejection{HTTPStatus: http.StatusUnprocessableEntity, ReasonKey: "automation.action_invalid", Detail: at}
		var shape *automation.ShapeError
		if err := automation.CheckShape(a); errors.As(err, &shape) {
			invalid.Detail = at + shape.Pointer
			return invalid
		} else if err != nil {
			return err
		}
		s, ok := m.exec.Catalog.Lookup(a.Name)
		if !ok || !s.SupportsVersion(a.Version) {
			invalid.Detail = at + "/version"
			return invalid
		}
		args, err := automation.Substitute(a, sampleID, sampleID, sampleID)
		if err != nil {
			return err
		}
		var argsErr *spec.ArgsError
		if err := s.ValidateArgs(args); errors.As(err, &argsErr) {
			invalid.Detail = at + "/args" + argsErr.Field
			return invalid
		} else if err != nil {
			return err
		}
		if field, err := checkActionScope(ctx, m, projectID, a); err != nil {
			return err
		} else if field != "" {
			invalid.Detail = at + "/args" + field
			return invalid
		}
	}
	return nil
}

// checkActionScope returns the pointer, relative to the action's args, of
// the first thing the action names outside the automation's scope, or ""
// when everything belongs to it.
func checkActionScope(ctx context.Context, m *Mutation, projectID *string, a automation.Action) (string, error) {
	var args struct {
		StatusID        *string         `json:"status_id"`
		LabelID         *string         `json:"label_id"`
		AssigneeActorID *string         `json:"assignee_actor_id"`
		Key             *string         `json:"key"`
		Value           json.RawMessage `json:"value"`
		Fields          struct {
			CycleID   *string `json:"cycle_id"`
			ReleaseID *string `json:"release_id"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(a.Args, &args); err != nil {
		return "", err
	}
	for _, e := range []struct {
		table, pointer string
		id             *string
	}{
		{"statuses", "/status_id", args.StatusID},
		{"labels", "/label_id", args.LabelID},
		{"cycles", "/fields/cycle_id", args.Fields.CycleID},
		{"releases", "/fields/release_id", args.Fields.ReleaseID},
	} {
		if e.id == nil {
			continue
		}
		if projectID == nil {
			return e.pointer, nil // they belong to projects
		}
		p, err := m.Tx.ProjectOf(ctx, e.table, *e.id)
		if errors.Is(err, store.ErrNotFound) || (err == nil && p != *projectID) {
			return e.pointer, nil
		}
		if err != nil {
			return "", err
		}
	}
	if args.AssigneeActorID != nil && *args.AssigneeActorID != automation.Actor {
		if ok, err := activeActor(ctx, m, *args.AssigneeActorID); err != nil || !ok {
			return "/assignee_actor_id", err
		}
	}
	if a.Name == "setCustomFieldValue" && args.Key != nil {
		f, err := m.Tx.FieldInScope(ctx, projectID, *args.Key)
		if errors.Is(err, store.ErrNotFound) || (err == nil && f.ArchivedAt != nil) {
			return "/key", nil
		}
		if err != nil {
			return "", err
		}
		var s string
		isActor := json.Unmarshal(args.Value, &s) == nil && s == automation.Actor
		switch {
		case isActor && f.Type != "actor":
			return "/value", nil
		case isActor:
		case !domain.ValidFieldValue(f.Type, fieldOptionIDs(f), args.Value):
			return "/value", nil
		case f.Type == "actor" && string(args.Value) != "null":
			if ok, err := activeActor(ctx, m, s); err != nil || !ok {
				return "/value", err
			}
		}
	}
	return "", nil
}

func fieldOptionIDs(f store.Field) []string {
	ids := make([]string, len(f.Options))
	for i, o := range f.Options {
		ids[i] = o.ID
	}
	return ids
}

// memberActor reports whether a is an active person, agent or app of the
// workspace. Contacts are actors too, but never members
// (specs/requests.md, Contacts).
func memberActor(a store.Actor) bool { return a.Status == "active" && a.Kind != "contact" }

func activeActor(ctx context.Context, m *Mutation, id string) (bool, error) {
	a, err := m.DB.GetActor(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil && memberActor(a), err
}

// runAsApplier returns the actor id of the applier's Automations agent,
// creating it when they have none.
func runAsApplier(ctx context.Context, m *Mutation) error {
	b := automationsAgent
	b.DisplayName = "msg:automation.agent_name"
	if m.exec.Message != nil {
		settings, err := m.DB.Settings(ctx)
		if err != nil {
			return err
		}
		b.DisplayName = m.exec.Message(settings.DefaultLocale, "automation.agent_name")
	}
	_, err := ensureBuiltinAgent(ctx, m, m.Applier(), b)
	return err
}

type createAutomationArgs struct {
	AutomationID string                  `json:"automation_id"`
	ProjectID    *string                 `json:"project_id"`
	Name         string                  `json:"name"`
	Enabled      *bool                   `json:"enabled"`
	Trigger      store.AutomationTrigger `json:"trigger"`
	Actions      json.RawMessage         `json:"actions"`
}

// createAutomation implements specs/mutations/createAutomation.md.
func createAutomation(ctx context.Context, m *Mutation) error {
	var a createAutomationArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	name := domain.NormalizeText(a.Name)
	if !domain.TextLengthBetween(name, 1, 100) {
		return InvalidArg("/name")
	}
	if err := checkTrigger(a.Trigger, "/trigger"); err != nil {
		return err
	}
	if err := mayManageAutomations(m); err != nil {
		return err
	}
	if a.ProjectID != nil {
		if _, err := lockOpenManagedProject(ctx, m, *a.ProjectID); err != nil {
			return err
		}
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "automations", a.AutomationID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/automation_id"}
	}
	if err := checkActions(ctx, m, a.ProjectID, a.Actions, "/actions"); err != nil {
		return err
	}
	if n, err := m.Tx.CountAutomations(ctx, a.ProjectID); err != nil {
		return err
	} else if n >= automation.MaxPerScope {
		return m.Reject("automation.limit_reached")
	}
	if err := runAsApplier(ctx, m); err != nil {
		return err
	}
	enabled := a.Enabled == nil || *a.Enabled
	au, err := m.Tx.InsertAutomation(ctx, store.Automation{ID: a.AutomationID, ProjectID: a.ProjectID, Name: name, Enabled: enabled,
		Trigger: normalTrigger(a.Trigger), Actions: compactJSON(a.Actions), RunAsActorID: m.Applier().Viewer.PrincipalID}, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "automation.created", automationSubject(au), struct {
		Automation wire.Automation `json:"automation"`
	}{wire.FromAutomation(au)})
}

// normalTrigger stores an absent and a null filter alike.
func normalTrigger(t store.AutomationTrigger) store.AutomationTrigger {
	if string(bytes.TrimSpace(t.Filter)) == "null" {
		t.Filter = nil
	}
	if t.Filter != nil {
		t.Filter = compactJSON(t.Filter)
	}
	return t
}

func compactJSON(raw json.RawMessage) json.RawMessage {
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		return raw
	}
	return b.Bytes()
}

// lockManagedAutomation locks an automation the caller may manage.
func lockManagedAutomation(ctx context.Context, m *Mutation, id string) (store.Automation, error) {
	if err := mayManageAutomations(m); err != nil {
		return store.Automation{}, err
	}
	au, err := m.Tx.LockAutomation(ctx, m.Caller.Viewer, id)
	if errors.Is(err, store.ErrNotFound) {
		return au, m.Reject("automation.not_found")
	}
	return au, err
}

type updateAutomationArgs struct {
	AutomationID string `json:"automation_id"`
	Fields       struct {
		Name    *string                  `json:"name"`
		Enabled *bool                    `json:"enabled"`
		Trigger *store.AutomationTrigger `json:"trigger"`
		Actions json.RawMessage          `json:"actions"`
	} `json:"fields"`
}

// updateAutomation implements specs/mutations/updateAutomation.md.
func updateAutomation(ctx context.Context, m *Mutation) error {
	var a updateAutomationArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	f := a.Fields
	var name string
	if f.Name != nil {
		name = domain.NormalizeText(*f.Name)
		if !domain.TextLengthBetween(name, 1, 100) {
			return InvalidArg("/fields/name")
		}
	}
	if f.Trigger != nil {
		if err := checkTrigger(*f.Trigger, "/fields/trigger"); err != nil {
			return err
		}
	}
	was, err := lockManagedAutomation(ctx, m, a.AutomationID)
	if err != nil {
		return err
	}
	if f.Actions != nil {
		if err := checkActions(ctx, m, was.ProjectID, f.Actions, "/fields/actions"); err != nil {
			return err
		}
	}
	next := was
	changes := map[string]map[string]any{}
	change := func(key string, from, to any) { changes[key] = map[string]any{"from": from, "to": to} }
	if f.Name != nil && name != was.Name {
		next.Name = name
		change("name", was.Name, name)
	}
	if f.Enabled != nil && *f.Enabled != was.Enabled {
		next.Enabled = *f.Enabled
		change("enabled", was.Enabled, next.Enabled)
	}
	if next.Enabled && was.DisabledReason != nil {
		next.DisabledReason = nil
		change("disabled_reason", *was.DisabledReason, nil)
	}
	if f.Trigger != nil {
		t := normalTrigger(*f.Trigger)
		if !sameValue(t, was.Trigger) {
			next.Trigger = t
			change("trigger", was.Trigger, t)
		}
	}
	if f.Actions != nil {
		actions := compactJSON(f.Actions)
		if !sameJSON(actions, was.Actions) {
			next.Actions = actions
			change("actions", was.Actions, actions)
		}
	}
	if runAs := m.Applier().Viewer.PrincipalID; runAs != was.RunAsActorID {
		next.RunAsActorID = runAs
		change("run_as_actor_id", was.RunAsActorID, runAs)
	}
	if len(changes) == 0 {
		return nil
	}
	if err := runAsApplier(ctx, m); err != nil {
		return err
	}
	au, err := m.Tx.UpdateAutomation(ctx, next, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "automation.updated", automationSubject(au), map[string]any{"changes": changes, "version": au.Version})
}

func sameValue(a, b any) bool {
	ra, err1 := json.Marshal(a)
	rb, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && sameJSON(ra, rb)
}

// deleteAutomation implements specs/mutations/deleteAutomation.md.
func deleteAutomation(ctx context.Context, m *Mutation) error {
	var a struct {
		AutomationID string `json:"automation_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	au, err := lockManagedAutomation(ctx, m, a.AutomationID)
	if err != nil {
		return err
	}
	if err := m.Tx.DeleteAutomation(ctx, au.ID); err != nil {
		return err
	}
	return m.Emit(ctx, "automation.deleted", automationSubject(au), struct{}{})
}
