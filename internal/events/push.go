package events

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/push"
	"github.com/meadowboard/server/internal/store"
)

// Push delivery settings (specs/notifications.md, Push delivery).
const (
	// pushTTL is how long a push service keeps a push for an offline device.
	pushTTL = 24 * time.Hour
	// pushLease is how long a claimed push is reserved for one server.
	pushLease = 2 * time.Minute
	// pushAttempts is how often a push is tried before it is given up.
	pushAttempts = 8
	pushBatch    = 100
)

// pushRetryDelay is the wait after a failed attempt: 30 seconds, doubling
// up to an hour.
func pushRetryDelay(attempts int) time.Duration {
	d := 30 * time.Second
	for i := 1; i < attempts && d < time.Hour; i++ {
		d *= 2
	}
	return min(d, time.Hour)
}

// Routes lists the workspaces. *store.DB (control plane) implements it.
type Routes interface {
	ListMigratableWorkspaces(ctx context.Context) ([]store.WorkspaceRoute, error)
}

// Pools opens workspace databases. *tenancy.Pools implements it.
type Pools interface {
	Get(ctx context.Context, workspaceID, dsnRef string) (*store.DB, error)
}

// Members looks up a person's role and locale. *store.DB (control plane)
// implements it.
type Members interface {
	GetMemberLocale(ctx context.Context, workspaceID, accountID string) (store.MemberLocale, error)
}

// Messages looks up localised text. *locales.Catalog implements it.
type Messages interface {
	Message(acceptLanguage, key string) string
}

// PushSender sends one push. *push.Sender implements it.
type PushSender interface {
	Send(ctx context.Context, m push.Message) (push.Result, error)
}

// PushDeliverer sends the pushes for new notifications from every
// workspace's outbox.
type PushDeliverer struct {
	Routes   Routes
	Pools    Pools
	Members  Members
	Messages Messages
	Sender   PushSender
	Now      func() time.Time
	Log      *slog.Logger
}

// Deliver sends every push that is due, once. A workspace that fails is
// logged, and the others are still delivered.
func (d *PushDeliverer) Deliver(ctx context.Context) error {
	routes, err := d.Routes.ListMigratableWorkspaces(ctx)
	if err != nil {
		return err
	}
	for _, r := range routes {
		db, err := d.Pools.Get(ctx, r.ID, r.DSNRef)
		if err == nil {
			err = d.deliverWorkspace(ctx, r.ID, db)
		}
		if err != nil && ctx.Err() == nil {
			d.Log.Error("push delivery failed", "workspace", r.Slug, "error", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// Run delivers now and then once per interval, until ctx ends.
func (d *PushDeliverer) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := d.Deliver(ctx); err != nil && ctx.Err() == nil {
			d.Log.Error("push delivery failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (d *PushDeliverer) deliverWorkspace(ctx context.Context, workspaceID string, db *store.DB) error {
	for {
		batch, err := db.ClaimPushDeliveries(ctx, d.Now(), pushLease, pushBatch)
		if err != nil {
			return err
		}
		for _, p := range batch {
			outcome, err := d.send(ctx, workspaceID, db, p)
			if err != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				d.Log.Warn("push not sent", "event_seq", p.EventSeq, "target", p.Target, "attempt", p.Attempts, "error", err)
			}
			now := d.Now()
			if outcome == store.PushRetry && p.Attempts >= pushAttempts {
				outcome = store.PushDropped
			}
			if err := db.FinishPushDelivery(ctx, p, outcome, now, now.Add(pushRetryDelay(p.Attempts))); err != nil {
				return err
			}
		}
		if len(batch) < pushBatch {
			return nil
		}
	}
}

// send sends one push, after checking that the person may still see the
// notification.
func (d *PushDeliverer) send(ctx context.Context, workspaceID string, db *store.DB, p store.PushDelivery) (store.PushOutcome, error) {
	if p.Subscription == nil || p.RecipientID == "" {
		return store.PushDropped, nil
	}
	actor, err := db.GetActor(ctx, p.RecipientID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (actor.Kind != "human" || actor.Status != "active")) {
		return store.PushDropped, nil
	}
	if err != nil {
		return store.PushRetry, err
	}
	member, err := d.Members.GetMemberLocale(ctx, workspaceID, actor.AccountID)
	if errors.Is(err, store.ErrNotFound) {
		return store.PushDropped, nil
	}
	if err != nil {
		return store.PushRetry, err
	}
	now := d.Now()
	viewer := store.Viewer{ActorID: actor.ID, PrincipalID: actor.ID, Role: member.Role, AllScopes: true, Now: now}
	visible, err := db.EventVisible(ctx, viewer, p.EventSeq)
	if err != nil {
		return store.PushRetry, err
	}
	if !visible {
		return store.PushDropped, nil
	}
	var created struct {
		Notification struct {
			ID     string  `json:"id"`
			Reason string  `json:"reason"`
			ItemID *string `json:"item_id"`
			Event  struct {
				Type    string `json:"type"`
				Subject struct {
					Kind string `json:"kind"`
					ID   string `json:"id"`
				} `json:"subject"`
			} `json:"event"`
		} `json:"notification"`
	}
	if err := json.Unmarshal(p.Notification, &created); err != nil {
		return store.PushDropped, err
	}
	n := created.Notification
	payload := pushPayload{NotificationID: n.ID, WorkspaceID: workspaceID, Title: d.Messages.Message(member.Locale, "push.generic")}
	if n.ItemID != nil {
		item, err := db.GetPushItem(ctx, *n.ItemID, now)
		switch {
		case errors.Is(err, store.ErrNotFound):
		case err != nil:
			return store.PushRetry, err
		case !item.Restricted:
			payload.Reason = n.Reason
			payload.Item = &pushItem{ID: item.ID, Ref: item.Ref, Title: item.Title}
			payload.Title = item.Ref + " " + item.Title
			payload.Body = d.Messages.Message(member.Locale, "push.reason."+n.Reason)
		}
	}
	if s := n.Event.Subject; s.Kind == "project_update" {
		projectID, name, err := db.ProjectOfUpdate(ctx, s.ID)
		switch {
		case errors.Is(err, store.ErrNotFound):
		case err != nil:
			return store.PushRetry, err
		default:
			payload.Reason = n.Reason
			payload.Project = &pushProject{ID: projectID, Name: name}
			payload.Title = name
			payload.Body = d.Messages.Message(member.Locale, "push.reason."+n.Reason)
		}
	}
	changeSetID := ""
	if s := n.Event.Subject; s.Kind == "change_set" {
		changeSetID = s.ID
		title, err := db.ChangeSetTitle(ctx, s.ID)
		switch {
		case errors.Is(err, store.ErrNotFound):
		case err != nil:
			return store.PushRetry, err
		default:
			key := "push.reason." + n.Reason
			if n.Reason == "change_set_decided" {
				key += "." + strings.TrimPrefix(n.Event.Type, "change_set.")
			}
			payload.Reason = n.Reason
			payload.ChangeSet = &pushChangeSet{ID: s.ID, Title: title}
			payload.Title = title
			payload.Body = d.Messages.Message(member.Locale, key)
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return store.PushDropped, err
	}
	msg := push.Message{Endpoint: p.Subscription.Endpoint, Keys: push.Keys{P256DH: p.Subscription.P256DH, Auth: p.Subscription.Auth},
		Payload: body, TTL: pushTTL, Urgency: urgency(n.Reason)}
	if n.ItemID != nil {
		msg.Topic = push.TopicFor(*n.ItemID)
	} else if changeSetID != "" {
		msg.Topic = push.TopicFor(changeSetID)
	} else if payload.Project != nil {
		msg.Topic = push.TopicFor(payload.Project.ID)
	}
	res, err := d.Sender.Send(ctx, msg)
	switch res {
	case push.Sent:
		return store.PushSent, nil
	case push.Gone:
		return store.PushGone, err
	case push.Rejected:
		return store.PushDropped, err
	default:
		return store.PushRetry, err
	}
}

type pushProject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type pushChangeSet struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type pushItem struct {
	ID    string `json:"id"`
	Ref   string `json:"ref"`
	Title string `json:"title"`
}

// pushPayload is the JSON a device receives (specs/notifications.md, Push
// delivery). For a confidential or embargoed item it holds only the ids
// and the generic title.
type pushPayload struct {
	NotificationID string         `json:"notification_id"`
	WorkspaceID    string         `json:"workspace_id"`
	Reason         string         `json:"reason,omitempty"`
	Item           *pushItem      `json:"item,omitempty"`
	ChangeSet      *pushChangeSet `json:"change_set,omitempty"`
	Project        *pushProject   `json:"project,omitempty"`
	Title          string         `json:"title"`
	Body           string         `json:"body,omitempty"`
}

func urgency(reason string) string {
	switch reason {
	case "mentioned", "assigned", "review_requested", "replied", "change_set_waiting":
		return "high"
	default:
		return "normal"
	}
}
