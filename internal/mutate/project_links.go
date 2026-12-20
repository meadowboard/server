package mutate

import (
	"context"
	"errors"
	"net/http"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// maxProjectLinks is how many links a project can have.
const maxProjectLinks = 50

func projectLinkSubject(l store.ProjectLink) store.Subject {
	return store.Subject{Kind: "project_link", ID: l.ID, ProjectID: l.ProjectID}
}

type addProjectLinkArgs struct {
	LinkID    string `json:"link_id"`
	ProjectID string `json:"project_id"`
	URL       string `json:"url"`
	Title     string `json:"title"`
}

// addProjectLink implements specs/mutations/addProjectLink.md.
func addProjectLink(ctx context.Context, m *Mutation) error {
	var a addProjectLinkArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if !httpsURL(a.URL) {
		return InvalidArg("/url")
	}
	a.Title = domain.NormalizeText(a.Title)
	if !domain.TextLengthBetween(a.Title, 1, 200) {
		return InvalidArg("/title")
	}
	p, err := lockOpenManagedProject(ctx, m, a.ProjectID)
	if err != nil {
		return err
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "project_links", a.LinkID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/link_id"}
	}
	if n, err := m.Tx.CountProjectLinks(ctx, p.ID); err != nil {
		return err
	} else if n >= maxProjectLinks {
		return m.Reject("project.links_full")
	}
	l := store.ProjectLink{ID: a.LinkID, ProjectID: p.ID, URL: a.URL, Title: a.Title, CreatedByID: m.Caller.Actor.ID, CreatedAt: m.Now}
	if err := m.Tx.InsertProjectLink(ctx, l); err != nil {
		return err
	}
	return m.Emit(ctx, "project_link.added", projectLinkSubject(l), struct {
		Link wire.ProjectLink `json:"link"`
	}{wire.FromProjectLink(l)})
}

// removeProjectLink implements specs/mutations/removeProjectLink.md.
func removeProjectLink(ctx context.Context, m *Mutation) error {
	var a struct {
		LinkID string `json:"link_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	l, err := m.Tx.LockProjectLink(ctx, m.Caller.Viewer, a.LinkID)
	if errors.Is(err, store.ErrNotFound) {
		// Removing again is applied without an event.
		if removed, err := m.Tx.WasRemoved(ctx, "project_link", a.LinkID, "project_link.removed"); err != nil || removed {
			return err
		}
		return m.Reject("project_link.not_found")
	}
	if err != nil {
		return err
	}
	if err := lockProjectOf(ctx, m, "project_link", l.ProjectID); err != nil {
		return err
	}
	if err := m.Tx.DeleteProjectLink(ctx, l.ID); err != nil {
		return err
	}
	return m.Emit(ctx, "project_link.removed", projectLinkSubject(l), struct{}{})
}
