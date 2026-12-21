package events

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/mail"
	"github.com/meadowboard/server/internal/store"
)

// Notification email settings (specs/notifications.md, Email delivery).
const (
	// notificationEmailDelay is how long a notification may stay unread
	// before it is emailed.
	notificationEmailDelay = 10 * time.Minute
	// notificationEmailWindow is how long after its creation a
	// notification may still be emailed.
	notificationEmailWindow = 24 * time.Hour
	// notificationEmailLines is how many notifications one email lists.
	notificationEmailLines = 20
	notificationEmailBatch = 500
)

// Accounts looks up a person's account. *store.DB (control plane)
// implements it.
type Accounts interface {
	GetAccount(ctx context.Context, id string) (store.Account, error)
}

// NotificationMailer emails people the notifications they haven't read,
// from every workspace.
type NotificationMailer struct {
	Routes   Routes
	Pools    Pools
	Members  Members
	Accounts Accounts
	Text     EmailText
	Mailer   mail.Sender
	// WorkspaceURL returns the public URL of a workspace, such as
	// https://acme.example.com/.
	WorkspaceURL func(slug string) *url.URL
	Now          func() time.Time
	Log          *slog.Logger
}

// Deliver sends every notification email that is due, once. A workspace
// that fails is logged, and the others are still delivered.
func (d *NotificationMailer) Deliver(ctx context.Context) error {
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
			d.Log.Error("notification emails failed", "workspace", r.Slug, "error", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// Run delivers now and then once per interval, until ctx ends.
func (d *NotificationMailer) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := d.Deliver(ctx); err != nil && ctx.Err() == nil {
			d.Log.Error("notification emails failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (d *NotificationMailer) deliverWorkspace(ctx context.Context, r store.WorkspaceRoute, db *store.DB) error {
	base := d.WorkspaceURL(r.Slug)
	if base == nil {
		// Without a public URL the email couldn't link anywhere; the
		// notifications wait, and are never emailed once 24 hours old.
		return nil
	}
	for {
		now := d.Now()
		batch, err := db.ClaimNotificationEmails(ctx, now.Add(-notificationEmailDelay), now, notificationEmailBatch)
		if err != nil {
			return err
		}
		var order []string
		byRecipient := map[string][]store.NotificationEmail{}
		for _, n := range batch {
			if !n.Pending || n.CreatedAt.Before(now.Add(-notificationEmailWindow)) {
				continue
			}
			if _, ok := byRecipient[n.RecipientID]; !ok {
				order = append(order, n.RecipientID)
			}
			byRecipient[n.RecipientID] = append(byRecipient[n.RecipientID], n)
		}
		for _, recipient := range order {
			list := byRecipient[recipient]
			err := d.send(ctx, r, base, db, recipient, list)
			if err != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				d.Log.Warn("notification email not sent", "workspace", r.Slug, "error", err)
				ids := make([]string, len(list))
				for i, n := range list {
					ids[i] = n.ID
				}
				if err := db.ReleaseNotificationEmails(ctx, ids); err != nil {
					return err
				}
			}
		}
		if len(batch) < notificationEmailBatch {
			return nil
		}
	}
}

// send emails one person the notifications in list that they still want
// by email and may still see. It sends nothing when none is left.
func (d *NotificationMailer) send(ctx context.Context, r store.WorkspaceRoute, base *url.URL, db *store.DB, recipientID string,
	list []store.NotificationEmail) error {
	actor, err := db.GetActor(ctx, recipientID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (actor.Kind != "human" || actor.Status != "active" || actor.AccountID == "")) {
		return nil
	}
	if err != nil {
		return err
	}
	member, err := d.Members.GetMemberLocale(ctx, r.ID, actor.AccountID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	account, err := d.Accounts.GetAccount(ctx, actor.AccountID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && account.Email == "") {
		return nil
	}
	if err != nil {
		return err
	}
	prefs, err := db.EmailPreferences(ctx, actor.ID)
	if err != nil {
		return err
	}
	now := d.Now()
	viewer := store.Viewer{ActorID: actor.ID, PrincipalID: actor.ID, Role: member.Role, AllScopes: true, Now: now}
	locale := member.Locale
	inbox := base.JoinPath("inbox").String()
	var lines []string
	count := 0
	for _, n := range list {
		if !prefs[n.Reason] {
			continue
		}
		visible, err := db.EventVisible(ctx, viewer, n.EventSeq)
		if err != nil {
			return err
		}
		if !visible {
			continue
		}
		count++
		if len(lines) == notificationEmailLines {
			continue
		}
		line, err := d.line(ctx, db, base, locale, n, now)
		if err != nil {
			return err
		}
		lines = append(lines, line)
	}
	if count == 0 {
		return nil
	}
	args := map[string]any{
		"workspace":   r.Slug,
		"count":       count,
		"more":        count - len(lines),
		"lines":       strings.Join(lines, "\n\n"),
		"inbox":       inbox,
		"preferences": base.JoinPath("preferences").String(),
	}
	return d.Mailer.Send(ctx, mail.Message{To: account.Email, Language: locale,
		Subject: d.Text.Format(locale, "email.notifications.subject", args),
		Body:    d.Text.Format(locale, "email.notifications.body", args)})
}

// line describes one notification, with a link. A confidential, embargoed
// or deleted item gets only the generic text and a link to the inbox.
func (d *NotificationMailer) line(ctx context.Context, db *store.DB, base *url.URL, locale string, n store.NotificationEmail,
	now time.Time) (string, error) {
	title := d.Text.Format(locale, "push.generic", nil)
	reason := ""
	link := base.JoinPath("inbox").String()
	reasonKey := "push.reason." + n.Reason
	switch {
	case n.ItemID != nil:
		item, err := db.GetPushItem(ctx, *n.ItemID, now)
		switch {
		case errors.Is(err, store.ErrNotFound):
		case err != nil:
			return "", err
		case !item.Restricted:
			title = item.Ref + " " + item.Title
			reason = d.Text.Format(locale, reasonKey, nil)
			link = base.JoinPath("projects", item.ProjectKey, "items", item.ID).String()
		}
	case n.SubjectKind == "project_update":
		_, name, err := db.ProjectOfUpdate(ctx, n.SubjectID)
		switch {
		case errors.Is(err, store.ErrNotFound):
		case err != nil:
			return "", err
		default:
			title = name
			reason = d.Text.Format(locale, reasonKey, nil)
		}
	case n.SubjectKind == "change_set":
		name, err := db.ChangeSetTitle(ctx, n.SubjectID)
		switch {
		case errors.Is(err, store.ErrNotFound):
		case err != nil:
			return "", err
		default:
			if n.Reason == "change_set_decided" {
				reasonKey += "." + strings.TrimPrefix(n.EventType, "change_set.")
			}
			title = name
			reason = d.Text.Format(locale, reasonKey, nil)
			link = base.JoinPath("changes", n.SubjectID).String()
		}
	}
	if reason == "" {
		return d.Text.Format(locale, "email.notifications.line_generic", map[string]any{"title": title, "url": link}), nil
	}
	return d.Text.Format(locale, "email.notifications.line", map[string]any{"title": title, "reason": reason, "url": link}), nil
}
