package mutate

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
)

type itemWatchArgs struct {
	ItemID string `json:"item_id"`
}

type itemWatchChangedPayload struct {
	Watching bool `json:"watching"`
}

// watchItem implements specs/mutations/watchItem.md.
func watchItem(ctx context.Context, m *Mutation) error { return setItemWatch(ctx, m, true) }

// unwatchItem implements specs/mutations/unwatchItem.md.
func unwatchItem(ctx context.Context, m *Mutation) error { return setItemWatch(ctx, m, false) }

func setItemWatch(ctx context.Context, m *Mutation, watching bool) error {
	var a itemWatchArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	it, err := m.Tx.LockItem(ctx, m.Caller.Viewer, a.ItemID)
	if errors.Is(err, store.ErrNotFound) {
		return m.Reject("item.not_found")
	}
	if err != nil {
		return err
	}
	changed, err := m.Tx.SetItemWatch(ctx, it.ID, m.Caller.Actor.ID, watching, m.Now)
	if err != nil || !changed {
		return err
	}
	return m.EmitToPerson(ctx, "item.watch_changed", itemSubject(it), m.Caller.Actor.ID, itemWatchChangedPayload{Watching: watching})
}

// mentionsChange is the body_md change of an item.updated or
// comment.edited payload.
type mentionsChange struct {
	Changes struct {
		AssigneeActorID *struct {
			To *string `json:"to"`
		} `json:"assignee_actor_id"`
		BodyMD *struct {
			From string `json:"from"`
			To   string `json:"to"`
		} `json:"body_md"`
	} `json:"changes"`
}

// watchAutomatically applies the automatic watching rules of
// specs/notifications.md to an event this mutation just appended: people
// watch an item they created, were assigned to, commented on or were
// mentioned in. Explicit choices are kept.
func watchAutomatically(ctx context.Context, m *Mutation, eventType string, subject store.Subject, payload json.RawMessage) error {
	var itemID string
	var watchers, mentioned []string
	switch eventType {
	case "item.created":
		var p struct {
			Item struct {
				AssigneeActorID *string `json:"assignee_actor_id"`
				BodyMD          string  `json:"body_md"`
			} `json:"item"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return err
		}
		itemID, watchers, mentioned = subject.ID, []string{m.Caller.Actor.ID}, domain.Mentions(p.Item.BodyMD)
		if p.Item.AssigneeActorID != nil {
			watchers = append(watchers, *p.Item.AssigneeActorID)
		}
	case "item.updated":
		var p mentionsChange
		if err := json.Unmarshal(payload, &p); err != nil {
			return err
		}
		itemID = subject.ID
		if c := p.Changes.AssigneeActorID; c != nil && c.To != nil {
			watchers = append(watchers, *c.To)
		}
		if c := p.Changes.BodyMD; c != nil {
			mentioned = domain.NewMentions(c.From, c.To)
		}
	case "comment.created":
		var p struct {
			Comment struct {
				ItemID string `json:"item_id"`
				BodyMD string `json:"body_md"`
			} `json:"comment"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return err
		}
		itemID, watchers, mentioned = p.Comment.ItemID, []string{m.Caller.Actor.ID}, domain.Mentions(p.Comment.BodyMD)
	case "comment.edited":
		var p mentionsChange
		if err := json.Unmarshal(payload, &p); err != nil {
			return err
		}
		if p.Changes.BodyMD == nil {
			return nil
		}
		var err error
		if itemID, err = m.Tx.CommentItemID(ctx, subject.ID); err != nil {
			return err
		}
		mentioned = domain.NewMentions(p.Changes.BodyMD.From, p.Changes.BodyMD.To)
	default:
		return nil
	}
	for _, id := range mentioned {
		sees, err := personSeesItem(ctx, m, id, itemID)
		if err != nil {
			return err
		}
		if sees {
			watchers = append(watchers, id)
		}
	}
	return m.Tx.WatchItemAutomatically(ctx, itemID, watchers, m.Now)
}

// personSeesItem reports whether actorID is an active human member who may
// see the item now. Unknown actors, agents and apps give false.
func personSeesItem(ctx context.Context, m *Mutation, actorID, itemID string) (bool, error) {
	v, ok, err := personViewer(ctx, m, actorID)
	if err != nil || !ok {
		return false, err
	}
	return m.Tx.CanSeeItem(ctx, v, itemID)
}

type projectFollowArgs struct {
	ProjectID string `json:"project_id"`
}

type projectFollowChangedPayload struct {
	Following bool `json:"following"`
}

// followProject implements specs/mutations/followProject.md.
func followProject(ctx context.Context, m *Mutation) error { return setProjectFollow(ctx, m, true) }

// unfollowProject implements specs/mutations/unfollowProject.md.
func unfollowProject(ctx context.Context, m *Mutation) error { return setProjectFollow(ctx, m, false) }

func setProjectFollow(ctx context.Context, m *Mutation, following bool) error {
	var a projectFollowArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	p, err := m.Tx.LockProject(ctx, m.Caller.Viewer, a.ProjectID)
	if errors.Is(err, store.ErrNotFound) {
		return m.Reject("project.not_found")
	}
	if err != nil {
		return err
	}
	changed, err := m.Tx.SetProjectFollow(ctx, p.ID, m.Caller.Actor.ID, following, m.Now)
	if err != nil || !changed {
		return err
	}
	return m.EmitToPerson(ctx, "project.follow_changed", store.Subject{Kind: "project", ID: p.ID, ProjectID: p.ID}, m.Caller.Actor.ID,
		projectFollowChangedPayload{Following: following})
}
