package store

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// eventVisible returns a predicate that is true when the viewer may
// receive event e now (specs/events.md: visibility is decided at delivery
// time). The rules, by subject kind:
//
//   - Events with a visibility scope go to owners and admins only, or for
//     agent_owner also to the owner of the agent they are about. person
//     events go only to the human they name, acting for themselves, and
//     only while the rules below let them see the event.
//   - project, status, label, cycle and release events, and those of a
//     project's fields, need the project to be visible. Events of
//     workspace-wide fields and settings go to every signed-in reader.
//   - item events need the item to be visible; item.access_* events also
//     need explicit access, and link events need the other item to be
//     visible too. Once an item is deleted, only its item.deleted
//     tombstone (and item.erased) is delivered, to viewers of its project, and for an item
//     that was last confidential only to owners and admins.
//   - comment and attachment events need their item to be visible, found
//     through the comment.created or attachment.added event so that events
//     about deleted comments and attachments are filtered the same way.
//   - proposal events need the proposal to be visible.
//   - team events go to every member who isn't a guest, and to guests in
//     the team.
//   - intake events go to readers of the intake's project who aren't
//     guests.
//   - request events go to those who may see the request now
//     (specs/requests.md), which needs requests:read; held submission
//     events to those who may see the intake's requests; contact events
//     to owners and admins with requests:read.
//   - initiative events go to every member who isn't a guest, except
//     those about one of its projects, which need the project to be
//     visible.
//   - view events of personal views are person events for the owner;
//     those of shared views need the view's project to be visible, or for
//     other scopes a viewer who isn't a guest or can see the view.
//   - actor events go to every member who isn't a guest.
//   - notification events go to the notification's recipient, while they
//     may see the event the notification is about.
//   - person events about an actor (their own preferences) need nothing
//     more.
//   - export events go to the actor that started the export.
//   - change set events go to the change set's author, owners and admins.
//   - Anything else goes to owners and admins only.
//
// Each kind also needs the scopes that reading that kind needs.
func (q *visibility) eventVisible(e string) string {
	return q.eventVisibleTo(e, true)
}

// eventVisibleTo is eventVisible. notifications says whether notification
// events may be visible; they never are when checking the event a
// notification is about, which is never itself a notification event.
func (q *visibility) eventVisibleTo(e string, notifications bool) string {
	admin := "false"
	if q.admin() {
		admin = "true"
	}
	has := func(scopes ...string) bool {
		if q.v.AllScopes {
			return true
		}
		for _, s := range scopes {
			if slices.Contains(q.v.Scopes, s) {
				return true
			}
		}
		return false
	}
	gate := func(ok bool, predicate func() string) string {
		if !ok {
			return "false"
		}
		return predicate()
	}
	projectOf := func(id string) string {
		return `EXISTS (SELECT 1 FROM projects p WHERE p.id = ` + id + ` AND ` + q.project("p") + `)`
	}
	itemVisible := func(id string) string {
		return `EXISTS (SELECT 1 FROM items i JOIN projects p ON p.id = i.project_id WHERE i.id = ` + id + ` AND ` + q.item("i", "p") + `)`
	}
	projectEvents := gate(has("projects:read", "items:read"), func() string { return projectOf(e + ".subject_project_id") })
	itemEvents := gate(has("items:read"), func() string {
		return `(EXISTS (SELECT 1 FROM items i JOIN projects p ON p.id = i.project_id WHERE i.id = ` + e + `.subject_id AND ` + q.item("i", "p") + `
				AND (` + e + `.type NOT IN ('item.access_granted', 'item.access_revoked') OR ` + q.explicit("i") + `)
				AND (` + e + `.type NOT IN ('item.link_added', 'item.link_removed') OR ` + itemVisible("("+e+".payload->>'to_item_id')::uuid") + `))
			OR (` + e + `.type IN ('item.deleted', 'item.erased') AND NOT EXISTS (SELECT 1 FROM items i WHERE i.id = ` + e + `.subject_id)
				AND ` + projectOf(e+".subject_project_id") + `
				AND (` + admin + ` OR NOT coalesce((SELECT coalesce((x.payload->'changes'->'confidential'->>'to')::boolean, (x.payload->'item'->>'confidential')::boolean)
					FROM events x WHERE x.subject_kind = 'item' AND x.subject_id = ` + e + `.subject_id
						AND (x.type = 'item.created' OR (x.type = 'item.confidentiality_changed' AND x.payload->'changes'->'confidential' IS NOT NULL))
					ORDER BY x.seq DESC LIMIT 1), true))))`
	})
	childEvents := func(kind, created, key string, scopes ...string) string {
		return gate(has("items:read") && (len(scopes) == 0 || has(scopes...)), func() string {
			return `(` + e + `.subject_kind = '` + kind + `' AND EXISTS (SELECT 1 FROM events c WHERE c.subject_kind = '` + kind + `' AND c.subject_id = ` + e + `.subject_id
				AND c.type = '` + created + `' AND ` + itemVisible("(c.payload->'"+key+"'->>'item_id')::uuid") + `))`
		})
	}
	proposalEvents := gate(has("items:read"), func() string {
		return `EXISTS (SELECT 1 FROM proposals pr WHERE pr.id = ` + e + `.subject_id AND ` + q.proposal("pr") + `)`
	})
	// Team events go to everyone who can see the team now; a deleted team
	// is seen by everyone but guests.
	teamEvents := gate(has("projects:read", "items:read"), func() string {
		if q.v.Role != "guest" {
			return "true"
		}
		return `EXISTS (SELECT 1 FROM teams t WHERE t.id = ` + e + `.subject_id AND ` + q.team("t") + `)`
	})
	// Events about shared views (and views that stop or start being
	// shared) go to whoever can see the view's scope: the project for
	// project views, everyone but guests otherwise, and guests only while
	// they can see the view. Personal views' events are person events.
	viewEvents := gate(has("projects:read", "items:read"), func() string {
		scope := `false`
		if q.v.Role != "guest" {
			scope = "true"
		}
		return `(CASE WHEN ` + e + `.subject_project_id IS NOT NULL THEN ` + projectOf(e+".subject_project_id") + `
			ELSE (` + scope + ` OR EXISTS (SELECT 1 FROM views w WHERE w.id = ` + e + `.subject_id AND ` + q.view("w") + `)) END)`
	})
	// Initiative events about one of its projects go to whoever can see
	// the project; the others go to everyone but guests
	// (specs/initiatives.md).
	initiativeEvents := gate(has("projects:read", "items:read") && q.v.Role != "guest", func() string {
		return `(CASE WHEN ` + e + `.subject_project_id IS NOT NULL THEN ` + projectOf(e+".subject_project_id") + ` ELSE true END)`
	})
	// Intake events go to readers of the project who aren't guests
	// (specs/intakes.md).
	intakeEvents := gate(has("projects:read", "items:read") && readsIntakes(q.v), func() string { return projectOf(e + ".subject_project_id") })
	// Held submission events go to those who may see the intake's
	// requests; contact events to owners and admins (specs/requests.md).
	heldEvents := gate(readsRequests(q.v), func() string {
		return `EXISTS (SELECT 1 FROM intakes n JOIN projects p ON p.id = n.project_id
			WHERE n.id = (` + e + `.payload->>'intake_id')::uuid AND ` + q.request("n", "p") + `)`
	})
	actorEvents := "false"
	if q.v.Role != "guest" && has("members:read") {
		actorEvents = "true"
	}
	agentOwner := admin
	if !q.admin() {
		agentOwner = `EXISTS (SELECT 1 FROM agents g WHERE g.actor_id = ` + e + `.subject_id AND g.owner_actor_id IN ` + q.actors() + `)`
	}
	notificationEvents := "false"
	if notifications && q.v.ActorID != "" && q.v.principal() == q.v.ActorID {
		notificationEvents = `EXISTS (SELECT 1 FROM notifications n JOIN events ns ON ns.seq = n.event_seq
			WHERE n.id = ` + e + `.subject_id AND n.recipient_actor_id = ` + q.arg(q.v.ActorID) + `::uuid AND ` + q.eventVisibleTo("ns", false) + `)`
	}
	// Export events go to the actor that started the export, and to owners
	// and admins.
	exportEvents := admin
	if q.v.ActorID != "" && !q.admin() {
		exportEvents = `EXISTS (SELECT 1 FROM exports x WHERE x.id = ` + e + `.subject_id AND x.actor_id = ` + q.arg(q.v.ActorID) + `::uuid)`
	}
	// Change set events go to owners and admins and to the change set's
	// author (specs/change-sets.md).
	changeSetEvents := gate(has("config:propose", "projects:write"), func() string {
		return `EXISTS (SELECT 1 FROM change_sets cs WHERE cs.id = ` + e + `.subject_id AND ` + q.changeSet("cs") + `)`
	})
	// Workspace settings events, and those of workspace-wide fields, go to
	// every signed-in viewer that may read projects or items
	// (specs/config.md, Settings; specs/fields.md).
	settingsEvents := gate(has("projects:read", "items:read") && q.v.ActorID != "", func() string { return "true" })
	person := "false"
	if q.v.ActorID != "" && q.v.principal() == q.v.ActorID {
		person = e + ".audience_actor_id = " + q.arg(q.v.ActorID) + "::uuid"
	}
	return `(CASE
		WHEN ` + e + `.visibility_scope = '` + VisibilityAdmins + `' THEN ` + admin + `
		WHEN ` + e + `.visibility_scope = '` + VisibilityAgentOwner + `' THEN ` + agentOwner + `
		WHEN ` + e + `.visibility_scope = '` + VisibilityPerson + `' AND NOT ` + person + ` THEN false
		WHEN ` + e + `.visibility_scope IS NOT NULL AND ` + e + `.visibility_scope <> '` + VisibilityPerson + `' THEN false
		WHEN ` + e + `.subject_kind = 'project' THEN ` + gate(has("projects:read", "items:read"), func() string { return projectOf(e + ".subject_id") }) + `
		WHEN ` + e + `.subject_kind IN ('status', 'label', 'cycle', 'release', 'project_update', 'item_template', 'document', 'project_link') THEN ` + projectEvents + `
		WHEN ` + e + `.subject_kind = 'team' THEN ` + teamEvents + `
		WHEN ` + e + `.subject_kind = 'initiative' THEN ` + initiativeEvents + `
		WHEN ` + e + `.subject_kind = 'intake' THEN ` + intakeEvents + `
		WHEN ` + e + `.subject_kind = 'request' THEN ` + q.requestOf(e+".subject_id") + `
		WHEN ` + e + `.subject_kind = 'held_submission' THEN ` + heldEvents + `
		WHEN ` + e + `.subject_kind = 'contact' THEN ` + gate(readsRequests(q.v) && q.admin(), func() string { return "true" }) + `
		WHEN ` + e + `.subject_kind = 'view' AND ` + e + `.visibility_scope = '` + VisibilityPerson + `' THEN ` + gate(has("projects:read", "items:read"), func() string { return "true" }) + `
		WHEN ` + e + `.subject_kind = 'view' THEN ` + viewEvents + `
		WHEN ` + e + `.subject_kind = 'item' THEN ` + itemEvents + `
		WHEN ` + e + `.subject_kind = 'comment' THEN ` + childEvents("comment", "comment.created", "comment", "comments:read") + `
		WHEN ` + e + `.subject_kind = 'attachment' THEN ` + childEvents("attachment", "attachment.added", "attachment") + `
		WHEN ` + e + `.subject_kind = 'worklog' THEN ` + childEvents("worklog", "worklog.logged", "worklog") + `
		WHEN ` + e + `.subject_kind = 'proposal' THEN ` + proposalEvents + `
		WHEN ` + e + `.subject_kind = 'actor' AND ` + e + `.visibility_scope = '` + VisibilityPerson + `' THEN true
		WHEN ` + e + `.type = 'actor.erased' THEN true
		WHEN ` + e + `.subject_kind = 'actor' THEN ` + actorEvents + `
		WHEN ` + e + `.subject_kind = 'notification' THEN ` + notificationEvents + `
		WHEN ` + e + `.subject_kind = 'export' THEN ` + exportEvents + `
		WHEN ` + e + `.subject_kind = 'settings' THEN ` + settingsEvents + `
		WHEN ` + e + `.subject_kind = 'field' AND ` + e + `.subject_project_id IS NOT NULL THEN ` + projectEvents + `
		WHEN ` + e + `.subject_kind = 'field' THEN ` + settingsEvents + `
		WHEN ` + e + `.subject_kind = 'change_set' THEN ` + changeSetEvents + `
		ELSE ` + admin + `
	END)`
}

// VisibleEventsAfter returns up to limit events with seq greater than
// after that the viewer may receive now, in seq order, and the seq to
// continue from: the last returned event's, or the head of the log when
// there are no more visible events, so a caller skips past events it may
// not see.
func (db *DB) VisibleEventsAfter(ctx context.Context, v Viewer, after int64, limit int) ([]Event, int64, error) {
	tx, err := db.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, 0, fmt.Errorf("store: read events: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var head int64
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(seq), 0) FROM events`).Scan(&head); err != nil {
		return nil, 0, fmt.Errorf("store: read event head: %w", err)
	}
	q := newVisibility(v, after, head)
	rows, err := tx.Query(ctx, `SELECT `+eventColumns+` FROM events e
		WHERE e.seq > $1 AND e.seq <= $2 AND `+q.eventVisible("e")+`
		ORDER BY e.seq LIMIT `+q.arg(limit), q.args...)
	if err != nil {
		return nil, 0, fmt.Errorf("store: read visible events: %w", err)
	}
	events, err := pgx.CollectRows(rows, scanEvent)
	if err != nil {
		return nil, 0, fmt.Errorf("store: read visible events: %w", err)
	}
	next := max(head, after)
	if len(events) == limit {
		next = events[len(events)-1].Seq
	}
	return events, next, nil
}

// CursorOlderThan reports whether resuming the feed after the cursor would
// replay events from before cutoff (specs/events.md, Retention): whether
// the first event after it occurred before cutoff. A cursor with no event
// after it is never too old.
func (db *DB) CursorOlderThan(ctx context.Context, after int64, cutoff time.Time) (bool, error) {
	var old bool
	err := db.pool.QueryRow(ctx, `SELECT coalesce(
			(SELECT occurred_at FROM events WHERE seq > $1 ORDER BY seq LIMIT 1) < $2, false)`, after, cutoff).Scan(&old)
	if err != nil {
		return false, fmt.Errorf("store: cursor age: %w", err)
	}
	return old, nil
}

// HeadSeq returns the seq of the latest event, or 0 when there is none.
func (db *DB) HeadSeq(ctx context.Context) (int64, error) {
	var head int64
	if err := db.pool.QueryRow(ctx, `SELECT coalesce(max(seq), 0) FROM events`).Scan(&head); err != nil {
		return 0, fmt.Errorf("store: event head: %w", err)
	}
	return head, nil
}
