package events

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"time"

	"github.com/meadowboard/server/internal/mail"
	"github.com/meadowboard/server/internal/store"
)

// Invitation email settings (specs/members.md, Invitations).
const (
	invitationEmailLease    = 2 * time.Minute
	invitationEmailAttempts = 8
	invitationEmailBatch    = 50
)

var errNoWorkspaceURL = errors.New("events: the workspace's public URL is unknown (MB_BASE_DOMAIN or MB_PUBLIC_URL)")

// EmailText formats localised email text. *locales.Catalog implements it.
type EmailText interface {
	Format(acceptLanguage, key string, args map[string]any) string
	Locale(acceptLanguage string) string
}

// InvitationMailer emails invited people from every workspace's outbox.
type InvitationMailer struct {
	Routes  Routes
	Pools   Pools
	Members Members
	Text    EmailText
	Mailer  mail.Sender
	// WorkspaceURL returns the public URL of a workspace, such as
	// https://acme.example.com/.
	WorkspaceURL func(slug string) *url.URL
	Now          func() time.Time
	Log          *slog.Logger
}

// Deliver sends every invitation email that is due, once. A workspace
// that fails is logged, and the others are still delivered.
func (d *InvitationMailer) Deliver(ctx context.Context) error {
	routes, err := d.Routes.ListMigratableWorkspaces(ctx)
	if err != nil {
		return err
	}
	for _, r := range routes {
		db, err := d.Pools.Get(ctx, r.ID, r.DSNRef)
		if err == nil {
			err = d.deliverWorkspace(ctx, r, db)
		}
		if err != nil && ctx.Err() == nil {
			d.Log.Error("invitation emails failed", "workspace", r.Slug, "error", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// Run delivers now and then once per interval, until ctx ends.
func (d *InvitationMailer) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := d.Deliver(ctx); err != nil && ctx.Err() == nil {
			d.Log.Error("invitation emails failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (d *InvitationMailer) deliverWorkspace(ctx context.Context, r store.WorkspaceRoute, db *store.DB) error {
	for {
		batch, err := db.ClaimInvitationEmails(ctx, d.Now(), invitationEmailLease, invitationEmailBatch)
		if err != nil {
			return err
		}
		for _, m := range batch {
			err := d.send(ctx, r, m)
			if err != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			now := d.Now()
			if err != nil && m.Attempts < invitationEmailAttempts {
				d.Log.Warn("invitation email not sent", "event_seq", m.EventSeq, "attempt", m.Attempts, "error", err)
				err = db.RetryOutboxDelivery(ctx, m.EventSeq, store.InvitationEmailTarget, now.Add(pushRetryDelay(m.Attempts)))
			} else {
				if err != nil {
					d.Log.Error("invitation email given up", "event_seq", m.EventSeq, "error", err)
				}
				err = db.MarkOutboxDelivered(ctx, m.EventSeq, store.InvitationEmailTarget, now)
			}
			if err != nil {
				return err
			}
		}
		if len(batch) < invitationEmailBatch {
			return nil
		}
	}
}

// send emails one invitation, unless it is no longer pending. It is
// written in the inviter's locale.
func (d *InvitationMailer) send(ctx context.Context, r store.WorkspaceRoute, m store.InvitationEmail) error {
	inv := m.Invitation
	if inv.AcceptedAt != nil || inv.RevokedAt != nil || !inv.ExpiresAt.After(d.Now()) {
		return nil
	}
	locale := d.Text.Locale("")
	if m.Inviter.AccountID != "" {
		member, err := d.Members.GetMemberLocale(ctx, r.ID, m.Inviter.AccountID)
		switch {
		case err == nil:
			locale = member.Locale
		case !errors.Is(err, store.ErrNotFound):
			return err
		}
	}
	base := d.WorkspaceURL(r.Slug)
	if base == nil {
		return errNoWorkspaceURL
	}
	link := base.JoinPath("sign-in")
	link.RawQuery = url.Values{"email": {inv.Email}}.Encode()
	days := int(inv.ExpiresAt.Sub(d.Now()).Hours()+23) / 24 // rounded up
	args := map[string]any{"inviter": m.Inviter.DisplayName, "workspace": r.Slug, "url": link.String(), "days": days}
	return d.Mailer.Send(ctx, mail.Message{To: inv.Email, Language: locale,
		Subject: d.Text.Format(locale, "email.invitation.subject", args),
		Body:    d.Text.Format(locale, "email.invitation.body", args)})
}
