package mutate

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

func projectUpdateSubject(u store.ProjectUpdate) store.Subject {
	return store.Subject{Kind: "project_update", ID: u.ID, ProjectID: u.ProjectID}
}

type postProjectUpdateArgs struct {
	UpdateID  string `json:"update_id"`
	ProjectID string `json:"project_id"`
	Health    string `json:"health"`
	BodyMD    string `json:"body_md"`
}

// postProjectUpdate implements specs/mutations/postProjectUpdate.md.
func postProjectUpdate(ctx context.Context, m *Mutation) error {
	var a postProjectUpdateArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	body := domain.NormalizeMarkdown(a.BodyMD)
	if strings.TrimSpace(body) == "" || !domain.TextLengthBetween(body, 1, 20000) {
		return InvalidArg("/body_md")
	}
	p, err := lockOpenManagedProject(ctx, m, a.ProjectID)
	if err != nil {
		return err
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "project_updates", a.UpdateID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/update_id"}
	}
	principal := m.Caller.Viewer.PrincipalID
	if principal == "" {
		principal = m.Caller.Actor.ID
	}
	u := store.ProjectUpdate{ID: a.UpdateID, ProjectID: p.ID, AuthorID: m.Caller.Actor.ID, OnBehalfOfID: principal,
		Health: a.Health, BodyMD: body, CreatedAt: m.Now, Version: 1}
	if err := m.Tx.InsertProjectUpdate(ctx, u); err != nil {
		return err
	}
	return m.Emit(ctx, "project_update.posted", projectUpdateSubject(u), struct {
		Update wire.ProjectUpdate `json:"update"`
	}{wire.FromProjectUpdate(u)})
}

type deleteProjectUpdateArgs struct {
	UpdateID string `json:"update_id"`
}

// deleteProjectUpdate implements specs/mutations/deleteProjectUpdate.md.
func deleteProjectUpdate(ctx context.Context, m *Mutation) error {
	var a deleteProjectUpdateArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	u, err := m.Tx.LockProjectUpdate(ctx, m.Caller.Viewer, a.UpdateID)
	if errors.Is(err, store.ErrNotFound) {
		// Deleting again is applied without an event.
		if deleted, err := m.Tx.WasDeleted(ctx, "project_update", a.UpdateID); err != nil || deleted {
			return err
		}
		return m.Reject("project_update.not_found")
	}
	if err != nil {
		return err
	}
	if _, err := lockOpenManagedProject(ctx, m, u.ProjectID); err != nil {
		var r *Rejection
		if errors.As(err, &r) && r.ReasonKey == "project.not_found" {
			return m.Reject("project_update.not_found")
		}
		return err
	}
	role := m.Caller.Viewer.Role
	if u.AuthorID != m.Caller.Actor.ID && role != "owner" && role != "admin" {
		return m.Reject("project_update.not_allowed")
	}
	if err := m.Tx.DeleteProjectUpdate(ctx, u.ID); err != nil {
		return err
	}
	return m.Emit(ctx, "project_update.deleted", projectUpdateSubject(u), struct{}{})
}
