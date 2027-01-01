package mutate

import (
	"context"
	"errors"
	"net/http"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

func documentSubject(d store.Document) store.Subject {
	return store.Subject{Kind: "document", ID: d.ID, ProjectID: d.ProjectID}
}

// checkDocumentText normalises a document's title and body and checks
// their lengths.
func checkDocumentText(title, body *string, prefix string) error {
	if title != nil {
		*title = domain.NormalizeText(*title)
		if !domain.TextLengthBetween(*title, 1, 200) {
			return InvalidArg(prefix + "/title")
		}
	}
	if body != nil {
		*body = domain.NormalizeMarkdown(*body)
		if !domain.TextLengthBetween(*body, 0, 200000) {
			return InvalidArg(prefix + "/body_md")
		}
	}
	return nil
}

type createDocumentArgs struct {
	DocumentID string `json:"document_id"`
	ProjectID  string `json:"project_id"`
	Title      string `json:"title"`
	BodyMD     string `json:"body_md"`
}

// createDocument implements specs/mutations/createDocument.md.
func createDocument(ctx context.Context, m *Mutation) error {
	var a createDocumentArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if err := checkDocumentText(&a.Title, &a.BodyMD, ""); err != nil {
		return err
	}
	p, err := lockOpenManagedProject(ctx, m, a.ProjectID)
	if err != nil {
		return err
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "documents", a.DocumentID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/document_id"}
	}
	d := store.Document{ID: a.DocumentID, ProjectID: p.ID, Title: a.Title, BodyMD: a.BodyMD,
		CreatedByID: m.Caller.Actor.ID, UpdatedByID: m.Caller.Actor.ID, CreatedAt: m.Now, UpdatedAt: m.Now, Version: 1}
	if err := m.Tx.InsertDocument(ctx, d); err != nil {
		return err
	}
	return m.Emit(ctx, "document.created", documentSubject(d), struct {
		Document wire.Document `json:"document"`
	}{wire.FromDocument(d)})
}

// lockManagedDocument locks a document whose project the caller may
// manage, reporting what the caller can't see as document.not_found.
func lockManagedDocument(ctx context.Context, m *Mutation, id string) (store.Document, error) {
	d, err := m.Tx.LockDocument(ctx, m.Caller.Viewer, id)
	if errors.Is(err, store.ErrNotFound) {
		return d, m.Reject("document.not_found")
	}
	if err != nil {
		return d, err
	}
	return d, lockProjectOf(ctx, m, "document", d.ProjectID)
}

type updateDocumentArgs struct {
	DocumentID      string `json:"document_id"`
	ExpectedVersion *int64 `json:"expected_version"`
	Fields          struct {
		Title  *string `json:"title"`
		BodyMD *string `json:"body_md"`
	} `json:"fields"`
}

// updateDocument implements specs/mutations/updateDocument.md.
func updateDocument(ctx context.Context, m *Mutation) error {
	var a updateDocumentArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	f := a.Fields
	if err := checkDocumentText(f.Title, f.BodyMD, "/fields"); err != nil {
		return err
	}
	was, err := lockManagedDocument(ctx, m, a.DocumentID)
	if err != nil {
		return err
	}
	if a.ExpectedVersion != nil && *a.ExpectedVersion != was.Version {
		return &Conflict{SubjectID: was.ID, Current: map[string]any{"title": was.Title, "body_md": was.BodyMD, "version": was.Version}}
	}
	next := was
	changes := map[string]fieldChange{}
	if f.Title != nil && *f.Title != was.Title {
		next.Title, changes["title"] = *f.Title, fieldChange{From: was.Title, To: *f.Title}
	}
	if f.BodyMD != nil && *f.BodyMD != was.BodyMD {
		next.BodyMD, changes["body_md"] = *f.BodyMD, fieldChange{From: was.BodyMD, To: *f.BodyMD}
	}
	if len(changes) == 0 {
		return nil
	}
	next.UpdatedByID, next.UpdatedAt = m.Caller.Actor.ID, m.Now
	version, err := m.Tx.UpdateDocument(ctx, next)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "document.updated", documentSubject(was), versionedChanges{Changes: changes, Version: version})
}

// deleteDocument implements specs/mutations/deleteDocument.md.
func deleteDocument(ctx context.Context, m *Mutation) error {
	var a struct {
		DocumentID string `json:"document_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	d, err := m.Tx.LockDocument(ctx, m.Caller.Viewer, a.DocumentID)
	if errors.Is(err, store.ErrNotFound) {
		// Deleting again is applied without an event.
		if deleted, err := m.Tx.WasDeleted(ctx, "document", a.DocumentID); err != nil || deleted {
			return err
		}
		return m.Reject("document.not_found")
	}
	if err != nil {
		return err
	}
	if err := lockProjectOf(ctx, m, "document", d.ProjectID); err != nil {
		return err
	}
	if err := m.Tx.DeleteDocument(ctx, d.ID); err != nil {
		return err
	}
	return m.Emit(ctx, "document.deleted", documentSubject(d), struct{}{})
}
