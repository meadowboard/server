package mutate

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/meadowboard/server/internal/store"
)

// StepPreview is what one step of a change set would do.
type StepPreview struct {
	Index         int
	Name          string
	Status        string // ok or rejected
	ReasonKey     string
	Detail        string
	Irreversible  bool
	ItemsAffected int
	Effects       []Effect
	// inverse undoes the step; worked out only when applying.
	inverse []changeSetStep
}

// Effect is a configuration event a step would record.
type Effect struct {
	Type    string
	Subject store.Subject
	Payload json.RawMessage
}

// Preview is what applying a change set would do now.
type Preview struct {
	ChangeSetID   string
	ConfigVersion int64
	OK            bool
	Steps         []StepPreview
}

// configKinds are the subject kinds of configuration events.
var configKinds = []string{"project", "status", "label", "cycle", "release", "team", "view", "field", "automation", "item_template", "intake", "initiative", "settings"}

// errPreviewed ends the preview transaction so that it rolls back.
var errPreviewed = errors.New("mutate: change set previewed")

// PreviewChangeSet runs every step of a change set in a transaction that
// is rolled back, and reports what each step would do
// (specs/change-sets.md, Preview). Steps run exactly as applying runs
// them, so preview and apply cannot disagree. A rejected step is rolled
// back on its own and the preview goes on, so every problem shows at once.
func (e *Executor) PreviewChangeSet(ctx context.Context, c Caller, id string) (Preview, *Rejection, error) {
	if c.Viewer.Role == "guest" {
		return Preview{}, Reject(http.StatusForbidden, "permission.denied"), nil
	}
	var out Preview
	var rej *Rejection
	err := e.DB.InTx(ctx, func(tx *store.Tx) error {
		cs, err := tx.LockChangeSet(ctx, c.Viewer, id)
		if errors.Is(err, store.ErrNotFound) {
			rej = Reject(http.StatusNotFound, "change_set.not_found")
			return errPreviewed
		} else if err != nil {
			return err
		}
		if cs.Status != "open" {
			rej = Reject(http.StatusUnprocessableEntity, "change_set.not_open")
			return errPreviewed
		}
		version, err := tx.ConfigVersion(ctx)
		if err != nil {
			return err
		}
		out = Preview{ChangeSetID: cs.ID, ConfigVersion: version, OK: true}
		steps, r, err := e.runChangeSet(ctx, tx, c, cs, nil)
		if err != nil {
			return err
		}
		if r != nil {
			rej = r
			return errPreviewed
		}
		for _, st := range steps {
			out.OK = out.OK && st.Status == "ok"
		}
		out.Steps = steps
		return errPreviewed
	})
	if err != nil && !errors.Is(err, errPreviewed) {
		return Preview{}, nil, err
	}
	return out, rej, nil
}

// runChangeSet runs the steps of a change set in tx, each in its own
// savepoint, and reports what each did. The steps run as the change set's
// author, acting for the person it drafted for, with the role of c, the
// person previewing or applying it: the author vouches for the change, c
// must be allowed to make it.
//
// apply is the applyChangeSet mutation when the change set is applied:
// the steps' events then refer to it, and the first rejected step rejects
// the whole change set with change_set.step_failed. Without it every step
// runs, for a preview.
func (e *Executor) runChangeSet(ctx context.Context, tx *store.Tx, c Caller, cs store.ChangeSet, apply *Mutation) ([]StepPreview, *Rejection, error) {
	author, rej, err := e.changeSetAuthor(ctx, cs, c)
	if err != nil || rej != nil {
		return nil, rej, err
	}
	var steps []changeSetStep
	if err := json.Unmarshal(cs.Steps, &steps); err != nil {
		return nil, nil, err
	}
	out := make([]StepPreview, 0, len(steps))
	for i, st := range steps {
		p := StepPreview{Index: i, Name: st.Name, Status: "ok", Effects: []Effect{}}
		s, ok := e.Catalog.Lookup(st.Name)
		handler, implemented := e.Handlers[st.Name]
		switch {
		case !ok || s.Config == nil:
			p.Status, p.ReasonKey = "rejected", "mutation.unknown"
		case !s.SupportsVersion(st.Version):
			p.Status, p.ReasonKey = "rejected", "mutation.version_unsupported"
		case !implemented:
			p.Status, p.ReasonKey = "rejected", "mutation.not_implemented"
		case !authorMay(author, s.Scopes):
			p.Status, p.ReasonKey = "rejected", "permission.scope_missing"
		}
		if p.Status != "ok" {
			if apply != nil {
				return nil, stepFailed(i), nil
			}
			out = append(out, p)
			continue
		}
		p.Irreversible = !s.Config.Reversible
		items := map[string]bool{}
		now, clientMutationID := e.Clock.Now(), e.IDs.NewID().String()
		var ref *store.MutationRef
		if apply != nil {
			now, clientMutationID = apply.Now, apply.Request.ClientMutationID
			ref = &store.MutationRef{Name: apply.Request.Name, ClientMutationID: clientMutationID}
		}
		var lastSeq int64
		err := tx.Savepoint(ctx, func(sp *store.Tx) error {
			if apply != nil {
				inv, err := e.inverseOf(ctx, sp, author, st, s)
				if err != nil {
					return err
				}
				p.inverse = inv
			}
			m := &Mutation{
				Tx: sp, DB: e.DB, RoleOf: e.RoleOf, Caller: author, Spec: s, Now: now, ids: e.IDs, exec: e,
				evidence: cs.Evidence, ref: ref, applier: &c,
				Request: Request{ClientMutationID: clientMutationID, Name: st.Name, Version: st.Version, Args: st.Args},
				onEvent: func(eventType string, subject store.Subject, payload json.RawMessage) {
					switch {
					case subject.Kind == "item":
						items[subject.ID] = true
					case slices.Contains(configKinds, subject.Kind):
						p.Effects = append(p.Effects, Effect{Type: eventType, Subject: subject, Payload: payload})
					}
				},
			}
			err := handler(ctx, m)
			lastSeq = m.lastSeq
			return err
		})
		var r *Rejection
		var conflict *Conflict
		switch {
		case errors.As(err, &r):
			p.Status, p.ReasonKey, p.Detail, p.Effects = "rejected", r.ReasonKey, r.Detail, []Effect{}
			items = nil
		case errors.As(err, &conflict):
			p.Status, p.ReasonKey, p.Effects = "rejected", "mutation.conflict", []Effect{}
			items = nil
		case err != nil:
			return nil, nil, err
		}
		if apply != nil {
			if p.Status != "ok" {
				return nil, stepFailed(i), nil
			}
			apply.lastSeq = max(apply.lastSeq, lastSeq)
		}
		p.ItemsAffected = len(items)
		out = append(out, p)
	}
	return out, nil, nil
}

// authorMay reports whether a change set's author holds the scopes a step
// needs. config:propose stands in for projects:write: drafting the change
// is what the author vouches for.
func authorMay(author Caller, scopes []string) bool {
	for _, scope := range scopes {
		if !hasScope(author, scope) && (scope != "projects:write" || !author.Has("config:propose")) {
			return false
		}
	}
	return true
}

// changeSetAuthor returns the caller a change set's steps run as: its
// author, acting for the person it drafted for, with c's role. The author
// and that person must still be active, and the author must still be
// allowed to draft.
func (e *Executor) changeSetAuthor(ctx context.Context, cs store.ChangeSet, c Caller) (Caller, *Rejection, error) {
	denied := Reject(http.StatusForbidden, "change_set.author_not_allowed")
	actor, err := e.DB.GetActor(ctx, cs.AuthorID)
	if err != nil {
		return Caller{}, nil, err
	}
	principal, err := e.DB.GetActor(ctx, cs.OnBehalfOfID)
	if err != nil {
		return Caller{}, nil, err
	}
	if actor.Status != "active" || principal.Status != "active" {
		return Caller{}, denied, nil
	}
	v := store.Viewer{ActorID: actor.ID, PrincipalID: principal.ID, Role: c.Viewer.Role, AllScopes: actor.Kind == "human", Now: e.Clock.Now()}
	if actor.Kind != "human" {
		if v.Scopes, err = e.DB.GrantedScopes(ctx, actor.ID); err != nil {
			return Caller{}, nil, err
		}
	}
	author := Caller{Actor: actor, Viewer: v}
	if !hasScope(author, "config:propose") {
		return Caller{}, denied, nil
	}
	return author, nil, nil
}

// stepFailed rejects applying a change set because step i would be
// rejected; previewing it shows why.
func stepFailed(i int) *Rejection {
	return &Rejection{HTTPStatus: http.StatusUnprocessableEntity, ReasonKey: "change_set.step_failed", Detail: "/steps/" + strconv.Itoa(i)}
}
