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

func releaseSubject(r store.Release) store.Subject {
	return store.Subject{Kind: "release", ID: r.ID, ProjectID: r.ProjectID}
}

type createReleaseArgs struct {
	ReleaseID     string  `json:"release_id"`
	ProjectID     string  `json:"project_id"`
	Name          string  `json:"name"`
	DescriptionMD string  `json:"description_md"`
	StartsOn      *string `json:"starts_on"`
	TargetOn      *string `json:"target_on"`
}

// releaseNameCheck normalises a release name and rejects one that is
// empty, too long or used by another release of the project.
func releaseNameCheck(ctx context.Context, m *Mutation, projectID, name, exceptID, pointer string) (string, error) {
	name = domain.NormalizeText(name)
	if !domain.TextLengthBetween(name, 1, 100) {
		return "", InvalidArg(pointer)
	}
	taken, err := m.Tx.ReleaseNameTaken(ctx, projectID, name, exceptID)
	if err != nil {
		return "", err
	}
	if taken {
		return "", m.Reject("release.name_taken")
	}
	return name, nil
}

// createRelease implements specs/mutations/createRelease.md.
func createRelease(ctx context.Context, m *Mutation) error {
	var a createReleaseArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	starts, err := parseOptionalDate(a.StartsOn)
	if err != nil {
		return InvalidArg("/starts_on")
	}
	target, err := parseOptionalDate(a.TargetOn)
	if err != nil {
		return InvalidArg("/target_on")
	}
	if !domain.TextLengthBetween(a.DescriptionMD, 0, 20000) {
		return InvalidArg("/description_md")
	}
	p, err := lockOpenManagedProject(ctx, m, a.ProjectID)
	if err != nil {
		return err
	}
	name, err := releaseNameCheck(ctx, m, p.ID, a.Name, "", "/name")
	if err != nil {
		return err
	}
	if !domain.DatesInOrder(starts, target) {
		return m.Reject("release.dates_invalid")
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "releases", a.ReleaseID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/release_id"}
	}
	r := store.Release{ID: a.ReleaseID, ProjectID: p.ID, Name: name, DescriptionMD: domain.NormalizeMarkdown(a.DescriptionMD),
		StartsOn: starts, TargetOn: target, Version: 1}
	if err := m.Tx.InsertRelease(ctx, r, m.Now); err != nil {
		return err
	}
	return m.Emit(ctx, "release.created", releaseSubject(r), struct {
		Release wire.Release `json:"release"`
	}{wire.FromRelease(r)})
}

// lockManagedRelease locks a release of a project the caller may manage.
func lockManagedRelease(ctx context.Context, m *Mutation, id string) (store.Release, error) {
	r, err := m.Tx.LockRelease(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return r, NotFound("release")
	} else if err != nil {
		return r, err
	}
	return r, lockProjectOf(ctx, m, "release", r.ProjectID)
}

type updateReleaseArgs struct {
	ReleaseID string `json:"release_id"`
	Fields    struct {
		Name          *string         `json:"name"`
		DescriptionMD *string         `json:"description_md"`
		StartsOn      json.RawMessage `json:"starts_on"`
		TargetOn      json.RawMessage `json:"target_on"`
	} `json:"fields"`
}

// updateRelease implements specs/mutations/updateRelease.md.
func updateRelease(ctx context.Context, m *Mutation) error {
	var a updateReleaseArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	starts, err := nullableDate(a.Fields.StartsOn)
	if err != nil {
		return InvalidArg("/fields/starts_on")
	}
	target, err := nullableDate(a.Fields.TargetOn)
	if err != nil {
		return InvalidArg("/fields/target_on")
	}
	r, err := lockManagedRelease(ctx, m, a.ReleaseID)
	if err != nil {
		return err
	}
	next := r
	changes := map[string]fieldChange{}
	if n := a.Fields.Name; n != nil {
		if next.Name, err = releaseNameCheck(ctx, m, r.ProjectID, *n, r.ID, "/fields/name"); err != nil {
			return err
		}
		if next.Name != r.Name {
			changes["name"] = fieldChange{From: r.Name, To: next.Name}
		}
	}
	if d := a.Fields.DescriptionMD; d != nil {
		if !domain.TextLengthBetween(*d, 0, 20000) {
			return InvalidArg("/fields/description_md")
		}
		next.DescriptionMD = domain.NormalizeMarkdown(*d)
		if next.DescriptionMD != r.DescriptionMD {
			changes["description_md"] = fieldChange{From: r.DescriptionMD, To: next.DescriptionMD}
		}
	}
	if starts != nil {
		next.StartsOn = *starts
		if !sameDate(next.StartsOn, r.StartsOn) {
			changes["starts_on"] = fieldChange{From: wire.DatePtr(r.StartsOn), To: wire.DatePtr(next.StartsOn)}
		}
	}
	if target != nil {
		next.TargetOn = *target
		if !sameDate(next.TargetOn, r.TargetOn) {
			changes["target_on"] = fieldChange{From: wire.DatePtr(r.TargetOn), To: wire.DatePtr(next.TargetOn)}
		}
	}
	if !domain.DatesInOrder(next.StartsOn, next.TargetOn) {
		return m.Reject("release.dates_invalid")
	}
	return saveRelease(ctx, m, r, next, changes)
}

// saveRelease writes next over r and emits release.updated, unless
// nothing changed.
func saveRelease(ctx context.Context, m *Mutation, r, next store.Release, changes map[string]fieldChange) error {
	if len(changes) == 0 {
		return nil
	}
	version, err := m.Tx.UpdateRelease(ctx, next, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "release.updated", releaseSubject(r), versionedChanges{Changes: changes, Version: version})
}

type shipReleaseArgs struct {
	ReleaseID        string          `json:"release_id"`
	MoveUnfinishedTo json.RawMessage `json:"move_unfinished_to"`
}

// shipRelease implements specs/mutations/shipRelease.md.
func shipRelease(ctx context.Context, m *Mutation) error {
	var a shipReleaseArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	moveTo, err := nullableID(a.MoveUnfinishedTo)
	if err != nil {
		return InvalidArg("/move_unfinished_to")
	}
	r, err := lockManagedRelease(ctx, m, a.ReleaseID)
	if err != nil {
		return err
	}
	if r.ReleasedAt != nil {
		return nil
	}
	if moveTo != nil && *moveTo != nil {
		target, err := m.Tx.LockRelease(ctx, **moveTo)
		if errors.Is(err, store.ErrNotFound) || (err == nil && (target.ProjectID != r.ProjectID || target.ID == r.ID || target.ReleasedAt != nil)) {
			return m.Reject("release.target_invalid")
		} else if err != nil {
			return err
		}
	}
	if moveTo != nil {
		items, err := m.Tx.LockUnfinishedReleaseItems(ctx, r.ID)
		if err != nil {
			return err
		}
		for _, it := range items {
			version, err := m.Tx.UpdateItem(ctx, it.ID, store.ItemChanges{ReleaseID: moveTo}, m.Now)
			if err != nil {
				return err
			}
			changes := map[string]fieldChange{"release_id": {From: it.ReleaseID, To: *moveTo}}
			if err := m.Emit(ctx, "item.updated", itemSubject(it), itemUpdatedPayload{Changes: changes, Version: version}); err != nil {
				return err
			}
		}
	}
	next := r
	now := m.Now
	next.ReleasedAt = &now
	return saveRelease(ctx, m, r, next, map[string]fieldChange{"released_at": {From: nil, To: now.UTC()}})
}

// reopenRelease implements specs/mutations/reopenRelease.md.
func reopenRelease(ctx context.Context, m *Mutation) error {
	var a deleteReleaseArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	r, err := lockManagedRelease(ctx, m, a.ReleaseID)
	if err != nil {
		return err
	}
	if r.ReleasedAt == nil {
		return nil
	}
	next := r
	next.ReleasedAt = nil
	return saveRelease(ctx, m, r, next, map[string]fieldChange{"released_at": {From: r.ReleasedAt.UTC(), To: nil}})
}

type deleteReleaseArgs struct {
	ReleaseID string `json:"release_id"`
}

// deleteRelease implements specs/mutations/deleteRelease.md.
func deleteRelease(ctx context.Context, m *Mutation) error {
	var a deleteReleaseArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	r, err := lockManagedRelease(ctx, m, a.ReleaseID)
	var rej *Rejection
	if errors.As(err, &rej) && rej.ReasonKey == "release.not_found" {
		if deleted, err := m.Tx.WasDeleted(ctx, "release", a.ReleaseID); err != nil || deleted {
			return err
		}
	}
	if err != nil {
		return err
	}
	if err := m.Tx.DeleteRelease(ctx, r.ID); err != nil {
		return err
	}
	return m.Emit(ctx, "release.deleted", releaseSubject(r), struct{}{})
}
