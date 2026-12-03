package mutate

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type addAttachmentArgs struct {
	AttachmentID string  `json:"attachment_id"`
	ItemID       string  `json:"item_id"`
	URL          string  `json:"url"`
	Name         string  `json:"name"`
	MIMEType     *string `json:"mime_type"`
	PreviewURL   *string `json:"preview_url"`
}

// httpsURL reports whether s is an absolute https URL with a host.
func httpsURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil // no user info: it often carries credentials
}

// addAttachment implements specs/mutations/addAttachment.md.
func addAttachment(ctx context.Context, m *Mutation) error {
	var a addAttachmentArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if !httpsURL(a.URL) {
		return InvalidArg("/url")
	}
	if a.PreviewURL != nil && !httpsURL(*a.PreviewURL) {
		return InvalidArg("/preview_url")
	}
	a.Name = domain.NormalizeText(a.Name)
	if !domain.TextLengthBetween(a.Name, 1, 255) {
		return InvalidArg("/name")
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "attachments", a.AttachmentID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/attachment_id"}
	}
	at := store.Attachment{
		ID: a.AttachmentID, ItemID: it.ID, URL: a.URL, Name: a.Name, MIMEType: a.MIMEType, PreviewURL: a.PreviewURL,
		CreatedBy: m.Caller.Actor.ID, CreatedAt: m.Now,
	}
	if m.Caller.Actor.Kind == "app" {
		at.SourceAppActorID = &m.Caller.Actor.ID
	}
	if err := m.Tx.InsertAttachment(ctx, at); err != nil {
		return err
	}
	subject := store.Subject{Kind: "attachment", ID: at.ID, ProjectID: it.ProjectID}
	return m.Emit(ctx, "attachment.added", subject, struct {
		Attachment wire.Attachment `json:"attachment"`
	}{wire.FromAttachment(at)})
}

type removeAttachmentArgs struct {
	AttachmentID string `json:"attachment_id"`
}

// removeAttachment implements specs/mutations/removeAttachment.md.
func removeAttachment(ctx context.Context, m *Mutation) error {
	var a removeAttachmentArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	at, err := m.Tx.LockAttachment(ctx, m.Caller.Viewer, a.AttachmentID)
	if errors.Is(err, store.ErrNotFound) {
		// Removing again is applied without an event.
		if removed, err := m.Tx.WasRemoved(ctx, "attachment", a.AttachmentID, "attachment.removed"); err != nil || removed {
			return err
		}
		if gone, err := m.Tx.ItemOfChildDeleted(ctx, "attachment", a.AttachmentID); err != nil || gone {
			return err
		}
		return m.Reject("attachment.not_found")
	}
	if err != nil {
		return err
	}
	if _, err := lockOpenProject(ctx, m, at.ProjectID); err != nil {
		return err
	}
	if err := m.Tx.DeleteAttachment(ctx, at.ID); err != nil {
		return err
	}
	subject := store.Subject{Kind: "attachment", ID: at.ID, ProjectID: at.ProjectID}
	return m.Emit(ctx, "attachment.removed", subject, struct {
		ItemID string `json:"item_id"`
	}{at.ItemID})
}
