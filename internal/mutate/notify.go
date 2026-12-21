package mutate

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// Notification reasons, in the order the first matching one wins
// (specs/notifications.md, When a notification is created).
const (
	reasonMentioned       = "mentioned"
	reasonAssigned        = "assigned"
	reasonReviewRequested = "review_requested"
	reasonProposalDecided = "proposal_decided"
	reasonReplied         = "replied"
	reasonCommented       = "commented"
	reasonStatusChanged   = "status_changed"
	reasonDueSoon         = store.DueSoon
	reasonOverdue         = store.Overdue
	reasonProjectUpdate   = "project_update_posted"
	reasonChangeSetWait   = "change_set_waiting"
	reasonChangeSetDone   = "change_set_decided"
)

type recipient struct {
	actorID string
	reason  string
}

// notify creates the notifications an event this mutation just appended
// calls for, each with its notification.created event for the recipient.
func notify(ctx context.Context, m *Mutation, seq int64, eventType string, subject store.Subject, payload json.RawMessage) error {
	recipients, itemID, err := notificationRecipients(ctx, m, eventType, subject, payload)
	if err != nil || len(recipients) == 0 {
		return err
	}
	var source *store.Event
	for _, r := range recipients {
		// Never about one's own change, or one made for them by their own
		// agent or app, except the request to review what it proposes, and
		// reminders, which are no one's change.
		reminder := r.reason == reasonDueSoon || r.reason == reasonOverdue
		if !reminder && (r.actorID == m.Caller.Actor.ID || (r.actorID == m.Caller.Viewer.PrincipalID && r.reason != reasonReviewRequested)) {
			continue
		}
		v, ok, err := personViewer(ctx, m, r.actorID)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		sees, err := m.Tx.EventVisibleTo(ctx, v, seq)
		if err != nil {
			return err
		}
		if !sees {
			continue
		}
		n := store.Notification{ID: m.NewID(), RecipientID: r.actorID, Reason: r.reason, EventSeq: seq, ItemID: itemID, CreatedAt: m.Now}
		added, err := m.Tx.InsertNotification(ctx, n)
		if err != nil {
			return err
		}
		if !added {
			continue
		}
		if source == nil {
			e, err := m.Tx.GetEventTx(ctx, seq)
			if err != nil {
				return err
			}
			source = &e
		}
		n.Event = *source
		var outbox []string
		if m.exec.Push {
			if outbox, err = m.Tx.PushTargets(ctx, r.actorID, r.reason, m.Now); err != nil {
				return err
			}
		}
		subject := store.Subject{Kind: "notification", ID: n.ID}
		if err := m.emitTo(ctx, "notification.created", subject, struct {
			Notification wire.Notification `json:"notification"`
		}{wire.FromNotification(m.exec.WorkspaceID, n)}, store.VisibilityPerson, r.actorID, outbox...); err != nil {
			return err
		}
	}
	return nil
}

// notificationRecipients applies the rules of specs/notifications.md to
// an event, and returns the candidates with their first matching reason,
// and the item the event is about.
func notificationRecipients(ctx context.Context, m *Mutation, eventType string, subject store.Subject, payload json.RawMessage) ([]recipient, string, error) {
	var out []recipient
	add := func(reason string, ids ...string) {
		for _, id := range ids {
			if !slices.ContainsFunc(out, func(r recipient) bool { return r.actorID == id }) {
				out = append(out, recipient{id, reason})
			}
		}
	}
	watchers := func(itemID string) ([]string, error) { return m.Tx.ItemWatchers(ctx, itemID) }
	switch eventType {
	case "item.created":
		var p struct {
			Item struct {
				AssigneeActorID *string `json:"assignee_actor_id"`
				BodyMD          string  `json:"body_md"`
			} `json:"item"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return nil, "", err
		}
		add(reasonMentioned, domain.Mentions(p.Item.BodyMD)...)
		if p.Item.AssigneeActorID != nil {
			add(reasonAssigned, *p.Item.AssigneeActorID)
		}
		return out, subject.ID, nil
	case "item.updated":
		var p struct {
			Changes struct {
				AssigneeActorID *struct {
					To *string `json:"to"`
				} `json:"assignee_actor_id"`
				BodyMD *struct {
					From string `json:"from"`
					To   string `json:"to"`
				} `json:"body_md"`
				StatusID *json.RawMessage `json:"status_id"`
			} `json:"changes"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return nil, "", err
		}
		if c := p.Changes.BodyMD; c != nil {
			add(reasonMentioned, domain.NewMentions(c.From, c.To)...)
		}
		if c := p.Changes.AssigneeActorID; c != nil && c.To != nil {
			add(reasonAssigned, *c.To)
		}
		if p.Changes.StatusID != nil {
			ids, err := watchers(subject.ID)
			if err != nil {
				return nil, "", err
			}
			add(reasonStatusChanged, ids...)
		}
		return out, subject.ID, nil
	case "comment.created":
		var p struct {
			Comment struct {
				ItemID          string  `json:"item_id"`
				ParentCommentID *string `json:"parent_comment_id"`
				BodyMD          string  `json:"body_md"`
			} `json:"comment"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return nil, "", err
		}
		add(reasonMentioned, domain.Mentions(p.Comment.BodyMD)...)
		if p.Comment.ParentCommentID != nil {
			ids, err := m.Tx.ThreadParticipants(ctx, *p.Comment.ParentCommentID)
			if err != nil {
				return nil, "", err
			}
			add(reasonReplied, ids...)
		}
		ids, err := watchers(p.Comment.ItemID)
		if err != nil {
			return nil, "", err
		}
		add(reasonCommented, ids...)
		return out, p.Comment.ItemID, nil
	case "comment.edited":
		var p mentionsChange
		if err := json.Unmarshal(payload, &p); err != nil {
			return nil, "", err
		}
		if p.Changes.BodyMD == nil {
			return nil, "", nil
		}
		itemID, err := m.Tx.CommentItemID(ctx, subject.ID)
		if err != nil {
			return nil, "", err
		}
		add(reasonMentioned, domain.NewMentions(p.Changes.BodyMD.From, p.Changes.BodyMD.To)...)
		return out, itemID, nil
	case "item.due_soon", "item.overdue":
		reason := reasonDueSoon
		if eventType == "item.overdue" {
			reason = reasonOverdue
		}
		ids, err := dueRecipients(ctx, m, subject.ID)
		if err != nil {
			return nil, "", err
		}
		add(reason, ids...)
		return out, subject.ID, nil
	case "project_update.posted":
		ids, err := m.Tx.ProjectFollowers(ctx, subject.ProjectID)
		if err != nil {
			return nil, "", err
		}
		add(reasonProjectUpdate, ids...)
		return out, "", nil
	case "change_set.created":
		// Only someone who can't apply it is waiting for a reviewer.
		if role := m.Caller.Viewer.Role; role == "owner" || role == "admin" || m.exec.Admins == nil {
			return nil, "", nil
		}
		ids, err := m.exec.Admins(ctx)
		if err != nil {
			return nil, "", err
		}
		add(reasonChangeSetWait, ids...)
		return out, "", nil
	case "change_set.applied", "change_set.discarded":
		_, principal, err := m.Tx.ChangeSetParties(ctx, subject.ID)
		if errors.Is(err, store.ErrNotFound) {
			return nil, "", nil
		}
		if err != nil {
			return nil, "", err
		}
		add(reasonChangeSetDone, principal)
		return out, "", nil
	case "proposal.created", "proposal.approved", "proposal.rejected", "proposal.conflict":
		_, principal, itemID, err := m.Tx.ProposalParties(ctx, subject.ID)
		if errors.Is(err, store.ErrNotFound) {
			return nil, "", nil
		}
		if err != nil {
			return nil, "", err
		}
		reason := reasonProposalDecided
		if eventType == "proposal.created" {
			reason = reasonReviewRequested
		}
		a, err := m.DB.GetActor(ctx, principal)
		if err != nil {
			return nil, "", err
		}
		switch {
		case a.Kind == "human":
			add(reason, principal)
		case reason == reasonReviewRequested && m.exec.Admins != nil:
			ids, err := m.exec.Admins(ctx)
			if err != nil {
				return nil, "", err
			}
			add(reason, ids...)
		}
		return out, itemID, nil
	}
	return nil, "", nil
}

// dueRecipients returns who a due-date reminder about an item goes to
// (specs/notifications.md, Due dates): a human assignee, the owner of an
// assigned agent, and otherwise the item's watchers.
func dueRecipients(ctx context.Context, m *Mutation, itemID string) ([]string, error) {
	assignee, err := m.Tx.ItemAssignee(ctx, itemID)
	if err != nil {
		return nil, err
	}
	if assignee != "" {
		a, err := m.DB.GetActor(ctx, assignee)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		switch {
		case err != nil:
		case a.Kind == "human":
			return []string{assignee}, nil
		case a.Kind == "agent":
			agent, err := m.DB.GetAgent(ctx, assignee)
			if errors.Is(err, store.ErrNotFound) {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			return []string{agent.OwnerActorID}, nil
		}
	}
	return m.Tx.ItemWatchers(ctx, itemID)
}

// personViewer returns the viewer of an active human member acting for
// themselves, or false when actorID is not one.
func personViewer(ctx context.Context, m *Mutation, actorID string) (store.Viewer, bool, error) {
	a, err := m.DB.GetActor(ctx, actorID)
	if errors.Is(err, store.ErrNotFound) {
		return store.Viewer{}, false, nil
	}
	if err != nil {
		return store.Viewer{}, false, err
	}
	if a.Kind != "human" || a.Status != "active" {
		return store.Viewer{}, false, nil
	}
	role, err := m.RoleOf(ctx, a)
	if errors.Is(err, store.ErrNotFound) {
		return store.Viewer{}, false, nil
	}
	if err != nil {
		return store.Viewer{}, false, err
	}
	return store.Viewer{ActorID: a.ID, PrincipalID: a.ID, Role: role, AllScopes: true, Now: m.Now}, true, nil
}
