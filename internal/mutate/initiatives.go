package mutate

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// maxInitiatives is how many initiatives a workspace may have
// (specs/initiatives.md).
const maxInitiatives = 500

func initiativeSubject(id string) store.Subject { return store.Subject{Kind: "initiative", ID: id} }

// checkInitiativeText normalises an initiative's name and description and
// reports the pointer of the first one out of bounds, under prefix.
func checkInitiativeText(name, description *string, prefix string) error {
	if name != nil {
		*name = domain.NormalizeText(*name)
		if !domain.TextLengthBetween(*name, 1, 100) {
			return InvalidArg(prefix + "/name")
		}
	}
	if description != nil {
		*description = domain.NormalizeMarkdown(*description)
		if !domain.TextLengthBetween(*description, 0, 20000) {
			return InvalidArg(prefix + "/description_md")
		}
	}
	return nil
}

// checkInitiativeLead rejects a lead that is not an active actor of the
// workspace.
func checkInitiativeLead(ctx context.Context, m *Mutation, lead *string) error {
	if lead == nil {
		return nil
	}
	if ok, err := activeActor(ctx, m, *lead); err != nil {
		return err
	} else if !ok {
		return m.Reject("initiative.lead_not_member")
	}
	return nil
}

type createInitiativeArgs struct {
	InitiativeID  string  `json:"initiative_id"`
	Name          string  `json:"name"`
	DescriptionMD string  `json:"description_md"`
	Status        string  `json:"status"`
	LeadActorID   *string `json:"lead_actor_id"`
	TargetOn      *string `json:"target_on"`
}

// createInitiative implements specs/mutations/createInitiative.md.
func createInitiative(ctx context.Context, m *Mutation) error {
	var a createInitiativeArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if err := checkInitiativeText(&a.Name, &a.DescriptionMD, ""); err != nil {
		return err
	}
	target, err := parseOptionalDate(a.TargetOn)
	if err != nil {
		return InvalidArg("/target_on")
	}
	if a.Status == "" {
		a.Status = "planned"
	}
	if m.Caller.Viewer.Role == "guest" {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "initiatives", a.InitiativeID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/initiative_id"}
	}
	if taken, err := m.Tx.InitiativeNameTaken(ctx, a.Name, ""); err != nil {
		return err
	} else if taken {
		return m.Reject("initiative.name_taken")
	}
	if n, err := m.Tx.CountInitiatives(ctx); err != nil {
		return err
	} else if n >= maxInitiatives {
		return m.Reject("initiative.limit_reached")
	}
	if err := checkInitiativeLead(ctx, m, a.LeadActorID); err != nil {
		return err
	}
	in := store.Initiative{ID: a.InitiativeID, Name: a.Name, DescriptionMD: a.DescriptionMD, Status: a.Status, LeadActorID: a.LeadActorID,
		TargetOn: target, CreatedAt: m.Now, UpdatedAt: m.Now, Version: 1}
	if err := m.Tx.InsertInitiative(ctx, in); err != nil {
		return err
	}
	return m.Emit(ctx, "initiative.created", initiativeSubject(in.ID), struct {
		Initiative wire.Initiative `json:"initiative"`
	}{wire.FromInitiative(in)})
}

// lockInitiative locks an initiative the caller may change.
func lockInitiative(ctx context.Context, m *Mutation, id string) (store.Initiative, error) {
	in, err := m.Tx.LockInitiative(ctx, m.Caller.Viewer, id)
	if errors.Is(err, store.ErrNotFound) {
		return in, NotFound("initiative")
	}
	return in, err
}

type updateInitiativeArgs struct {
	InitiativeID string `json:"initiative_id"`
	Fields       struct {
		Name          *string         `json:"name"`
		DescriptionMD *string         `json:"description_md"`
		Status        *string         `json:"status"`
		LeadActorID   json.RawMessage `json:"lead_actor_id"`
		TargetOn      json.RawMessage `json:"target_on"`
	} `json:"fields"`
}

// updateInitiative implements specs/mutations/updateInitiative.md.
func updateInitiative(ctx context.Context, m *Mutation) error {
	var a updateInitiativeArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	f := a.Fields
	if err := checkInitiativeText(f.Name, f.DescriptionMD, "/fields"); err != nil {
		return err
	}
	lead, err := nullableID(f.LeadActorID)
	if err != nil {
		return InvalidArg("/fields/lead_actor_id")
	}
	target, err := nullableDate(f.TargetOn)
	if err != nil {
		return InvalidArg("/fields/target_on")
	}
	was, err := lockInitiative(ctx, m, a.InitiativeID)
	if err != nil {
		return err
	}
	next := was
	changes := map[string]fieldChange{}
	if f.Name != nil && *f.Name != was.Name {
		if taken, err := m.Tx.InitiativeNameTaken(ctx, *f.Name, was.ID); err != nil {
			return err
		} else if taken {
			return m.Reject("initiative.name_taken")
		}
		next.Name, changes["name"] = *f.Name, fieldChange{From: was.Name, To: *f.Name}
	}
	if f.DescriptionMD != nil && *f.DescriptionMD != was.DescriptionMD {
		next.DescriptionMD, changes["description_md"] = *f.DescriptionMD, fieldChange{From: was.DescriptionMD, To: *f.DescriptionMD}
	}
	if f.Status != nil && *f.Status != was.Status {
		next.Status, changes["status"] = *f.Status, fieldChange{From: was.Status, To: *f.Status}
	}
	if lead != nil && !sameID(*lead, was.LeadActorID) {
		if err := checkInitiativeLead(ctx, m, *lead); err != nil {
			return err
		}
		next.LeadActorID, changes["lead_actor_id"] = *lead, fieldChange{From: was.LeadActorID, To: *lead}
	}
	if target != nil && !sameDate(*target, was.TargetOn) {
		next.TargetOn, changes["target_on"] = *target, fieldChange{From: wire.DatePtr(was.TargetOn), To: wire.DatePtr(*target)}
	}
	if len(changes) == 0 {
		return nil
	}
	version, err := m.Tx.UpdateInitiative(ctx, next, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "initiative.updated", initiativeSubject(was.ID), versionedChanges{Changes: changes, Version: version})
}

func sameID(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// deleteInitiative implements specs/mutations/deleteInitiative.md.
func deleteInitiative(ctx context.Context, m *Mutation) error {
	var a struct {
		InitiativeID string `json:"initiative_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	in, err := lockInitiative(ctx, m, a.InitiativeID)
	var r *Rejection
	if errors.As(err, &r) && r.ReasonKey == "initiative.not_found" && m.Caller.Viewer.Role != "guest" {
		// Deleting again is applied without an event.
		if deleted, err := m.Tx.WasDeleted(ctx, "initiative", a.InitiativeID); err != nil || deleted {
			return err
		}
	}
	if err != nil {
		return err
	}
	if err := m.Tx.DeleteInitiative(ctx, in.ID); err != nil {
		return err
	}
	return m.Emit(ctx, "initiative.deleted", initiativeSubject(in.ID), struct{}{})
}

type initiativeProjectArgs struct {
	InitiativeID string `json:"initiative_id"`
	ProjectID    string `json:"project_id"`
}

// changeInitiativeProject implements addInitiativeProject and
// removeInitiativeProject (specs/mutations/addInitiativeProject.md).
func changeInitiativeProject(add bool) Handler {
	return func(ctx context.Context, m *Mutation) error {
		var a initiativeProjectArgs
		if err := m.DecodeArgs(&a); err != nil {
			return InvalidArg("")
		}
		in, err := lockInitiative(ctx, m, a.InitiativeID)
		if err != nil {
			return err
		}
		p, err := lockOpenManagedProject(ctx, m, a.ProjectID)
		if err != nil {
			return err
		}
		var changed bool
		if add {
			changed, err = m.Tx.AddInitiativeProject(ctx, in.ID, p.ID, m.Now)
		} else {
			changed, err = m.Tx.RemoveInitiativeProject(ctx, in.ID, p.ID)
		}
		if err != nil || !changed {
			return err
		}
		event := "initiative.project_removed"
		if add {
			event = "initiative.project_added"
		}
		// The event is about the project too, so only those who can see
		// the project learn that it is in the initiative.
		return m.Emit(ctx, event, store.Subject{Kind: "initiative", ID: in.ID, ProjectID: p.ID}, struct {
			ProjectID string `json:"project_id"`
		}{p.ID})
	}
}
