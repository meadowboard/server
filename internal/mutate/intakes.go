package mutate

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// maxIntakes is how many intakes a workspace may have (specs/intakes.md).
const maxIntakes = 50

// intakeKey is the form of an intake's key (IntakeKey in
// specs/openapi/v1.yaml); the schema checks its length.
var intakeKey = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

func intakeSubject(n store.Intake) store.Subject {
	return store.Subject{Kind: "intake", ID: n.ID, ProjectID: n.ProjectID}
}

// checkIntakeText normalises an intake's name and description and reports
// the pointer of the first value out of bounds, under prefix.
func checkIntakeText(name, key, description *string, prefix string) error {
	if name != nil {
		*name = domain.NormalizeText(*name)
		if !domain.TextLengthBetween(*name, 1, 100) {
			return InvalidArg(prefix + "/name")
		}
	}
	if key != nil && !intakeKey.MatchString(*key) {
		return InvalidArg(prefix + "/key")
	}
	if description != nil {
		*description = domain.NormalizeMarkdown(*description)
		if !domain.TextLengthBetween(*description, 0, 5000) {
			return InvalidArg(prefix + "/description_md")
		}
	}
	return nil
}

// requireIntakeAdmin rejects callers whose role is not owner or admin:
// only they change intakes (specs/intakes.md).
func requireIntakeAdmin(m *Mutation) error {
	if r := m.Caller.Viewer.Role; r != "owner" && r != "admin" {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	return nil
}

// checkIntakeHandlers checks the handlers that are not in kept: each must
// be an active person or agent of the workspace who can see the project
// and isn't a guest. It returns all of them sorted, without duplicates.
func checkIntakeHandlers(ctx context.Context, m *Mutation, projectID string, ids, kept []string) ([]string, error) {
	out := slices.Compact(slices.Sorted(slices.Values(ids)))
	for _, id := range out {
		if slices.Contains(kept, id) {
			continue
		}
		a, err := m.DB.GetActor(ctx, id)
		if errors.Is(err, store.ErrNotFound) || (err == nil && (a.Status != "active" || (a.Kind != "human" && a.Kind != "agent"))) {
			return nil, m.Reject("intake.handler_not_member")
		} else if err != nil {
			return nil, err
		}
		role, err := m.RoleOf(ctx, a)
		if errors.Is(err, store.ErrNotFound) {
			return nil, m.Reject("intake.handler_not_member")
		} else if err != nil {
			return nil, err
		}
		if role == "guest" {
			return nil, m.Reject("intake.handler_cannot_see_project")
		}
		sees, err := assigneeSees(ctx, m, a, projectID, false)
		if errors.Is(err, store.ErrNotFound) {
			return nil, m.Reject("intake.handler_not_member")
		} else if err != nil {
			return nil, err
		}
		if !sees {
			return nil, m.Reject("intake.handler_cannot_see_project")
		}
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// checkIntakeUnique rejects a name or key another intake has.
func checkIntakeUnique(ctx context.Context, m *Mutation, name, key *string, exceptID string) error {
	if name != nil {
		if taken, err := m.Tx.IntakeNameTaken(ctx, *name, exceptID); err != nil {
			return err
		} else if taken {
			return m.Reject("intake.name_taken")
		}
	}
	if key != nil {
		if taken, err := m.Tx.IntakeKeyTaken(ctx, *key, exceptID); err != nil {
			return err
		} else if taken {
			return m.Reject("intake.key_taken")
		}
	}
	return nil
}

type createIntakeArgs struct {
	IntakeID        string   `json:"intake_id"`
	ProjectID       string   `json:"project_id"`
	Kind            string   `json:"kind"`
	Name            string   `json:"name"`
	Key             string   `json:"key"`
	DescriptionMD   string   `json:"description_md"`
	Accepting       *bool    `json:"accepting"`
	HandlerActorIDs []string `json:"handler_actor_ids"`
	ReplyName       string   `json:"reply_name"`
	RetentionDays   int      `json:"retention_days"`
}

// createIntake implements specs/mutations/createIntake.md.
func createIntake(ctx context.Context, m *Mutation) error {
	var a createIntakeArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if err := checkIntakeText(&a.Name, &a.Key, &a.DescriptionMD, ""); err != nil {
		return err
	}
	if a.Accepting == nil {
		a.Accepting = new(true)
	}
	if a.ReplyName == "" {
		a.ReplyName = "workspace"
	}
	if a.RetentionDays == 0 {
		a.RetentionDays = 730
	}
	if err := requireIntakeAdmin(m); err != nil {
		return err
	}
	p, err := lockOpenManagedProject(ctx, m, a.ProjectID)
	if err != nil {
		return err
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "intakes", a.IntakeID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/intake_id"}
	}
	if err := checkIntakeUnique(ctx, m, &a.Name, &a.Key, ""); err != nil {
		return err
	}
	if n, err := m.Tx.CountIntakes(ctx); err != nil {
		return err
	} else if n >= maxIntakes {
		return m.Reject("intake.limit_reached")
	}
	handlers, err := checkIntakeHandlers(ctx, m, p.ID, a.HandlerActorIDs, nil)
	if err != nil {
		return err
	}
	n := store.Intake{ID: a.IntakeID, ProjectID: p.ID, Kind: a.Kind, Name: a.Name, Key: a.Key, DescriptionMD: a.DescriptionMD,
		Accepting: *a.Accepting, HandlerActorIDs: handlers, ReplyName: a.ReplyName, RetentionDays: a.RetentionDays,
		CreatedAt: m.Now, UpdatedAt: m.Now, Version: 1}
	if err := m.Tx.InsertIntake(ctx, n); err != nil {
		return err
	}
	return m.Emit(ctx, "intake.created", intakeSubject(n), struct {
		Intake wire.Intake `json:"intake"`
	}{wire.FromIntake(n)})
}

// lockManagedIntake locks an intake of an open project the caller may
// change.
func lockManagedIntake(ctx context.Context, m *Mutation, id string) (store.Intake, error) {
	n, err := m.Tx.LockIntake(ctx, m.Caller.Viewer, id)
	if errors.Is(err, store.ErrNotFound) {
		return n, NotFound("intake")
	} else if err != nil {
		return n, err
	}
	if err := requireIntakeAdmin(m); err != nil {
		return n, err
	}
	return n, lockProjectOf(ctx, m, "intake", n.ProjectID)
}

type updateIntakeArgs struct {
	IntakeID string `json:"intake_id"`
	Fields   struct {
		Name            *string   `json:"name"`
		Key             *string   `json:"key"`
		DescriptionMD   *string   `json:"description_md"`
		Accepting       *bool     `json:"accepting"`
		HandlerActorIDs *[]string `json:"handler_actor_ids"`
		ReplyName       *string   `json:"reply_name"`
		RetentionDays   *int      `json:"retention_days"`
	} `json:"fields"`
}

// updateIntake implements specs/mutations/updateIntake.md.
func updateIntake(ctx context.Context, m *Mutation) error {
	var a updateIntakeArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	f := a.Fields
	if err := checkIntakeText(f.Name, f.Key, f.DescriptionMD, "/fields"); err != nil {
		return err
	}
	was, err := lockManagedIntake(ctx, m, a.IntakeID)
	if err != nil {
		return err
	}
	next := was
	changes := map[string]fieldChange{}
	if f.Name != nil && *f.Name != was.Name {
		if err := checkIntakeUnique(ctx, m, f.Name, nil, was.ID); err != nil {
			return err
		}
		next.Name, changes["name"] = *f.Name, fieldChange{From: was.Name, To: *f.Name}
	}
	if f.Key != nil && *f.Key != was.Key {
		if err := checkIntakeUnique(ctx, m, nil, f.Key, was.ID); err != nil {
			return err
		}
		next.Key, changes["key"] = *f.Key, fieldChange{From: was.Key, To: *f.Key}
	}
	if f.DescriptionMD != nil && *f.DescriptionMD != was.DescriptionMD {
		next.DescriptionMD, changes["description_md"] = *f.DescriptionMD, fieldChange{From: was.DescriptionMD, To: *f.DescriptionMD}
	}
	if f.Accepting != nil && *f.Accepting != was.Accepting {
		next.Accepting, changes["accepting"] = *f.Accepting, fieldChange{From: was.Accepting, To: *f.Accepting}
	}
	if f.HandlerActorIDs != nil {
		handlers, err := checkIntakeHandlers(ctx, m, was.ProjectID, *f.HandlerActorIDs, was.HandlerActorIDs)
		if err != nil {
			return err
		}
		before := was.HandlerActorIDs
		if before == nil {
			before = []string{}
		}
		if !slices.Equal(handlers, before) {
			next.HandlerActorIDs, changes["handler_actor_ids"] = handlers, fieldChange{From: before, To: handlers}
		}
	}
	if f.ReplyName != nil && *f.ReplyName != was.ReplyName {
		next.ReplyName, changes["reply_name"] = *f.ReplyName, fieldChange{From: was.ReplyName, To: *f.ReplyName}
	}
	if f.RetentionDays != nil && *f.RetentionDays != was.RetentionDays {
		next.RetentionDays, changes["retention_days"] = *f.RetentionDays, fieldChange{From: was.RetentionDays, To: *f.RetentionDays}
	}
	if len(changes) == 0 {
		return nil
	}
	version, err := m.Tx.UpdateIntake(ctx, next, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "intake.updated", intakeSubject(was), versionedChanges{Changes: changes, Version: version})
}

// deleteIntake implements specs/mutations/deleteIntake.md.
func deleteIntake(ctx context.Context, m *Mutation) error {
	var a struct {
		IntakeID string `json:"intake_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	n, err := lockManagedIntake(ctx, m, a.IntakeID)
	var r *Rejection
	if errors.As(err, &r) && r.ReasonKey == "intake.not_found" && requireIntakeAdmin(m) == nil {
		// Deleting again is applied without an event.
		if deleted, err := m.Tx.WasDeleted(ctx, "intake", a.IntakeID); err != nil || deleted {
			return err
		}
	}
	if err != nil {
		return err
	}
	if has, err := m.Tx.IntakeHasRequests(ctx, n.ID); err != nil {
		return err
	} else if has {
		return m.Reject("intake.has_requests")
	}
	if err := m.Tx.DeleteIntake(ctx, n.ID); err != nil {
		return err
	}
	return m.Emit(ctx, "intake.deleted", intakeSubject(n), struct{}{})
}
