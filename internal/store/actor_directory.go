package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

// ActorFilter narrows ListActors (specs/openapi/v1.yaml, listActors).
type ActorFilter struct {
	Kind            string   // human, agent or app; empty for every kind
	Words           []string // folded like foldSQL; each must start a word of the display name
	ProjectID       string   // only members of this project, which the viewer must see
	ItemID          string   // only actors with explicit access to this item, which the viewer must see
	IncludeDisabled bool
	IDs             []string // only these actors, disabled ones included
}

// ErrItemNotFound is returned by ListActors when the filter's item does not
// exist or the viewer cannot see it.
var ErrItemNotFound = errors.New("store: item not found")

// ActorCursor is the position after which ListActors continues.
type ActorCursor struct {
	DisplayName string
	ID          string
}

// actor returns a predicate that is true when the viewer may see actor a
// (specs/permissions.md, Actors). Owners, admins and members see every
// actor. Guests see themselves, the members of projects they can see, and
// the actors referenced by what they can see.
func (q *visibility) actor(a string) string {
	if q.v.ActorID == "" {
		return "false"
	}
	if q.v.Role != "guest" {
		return "true"
	}
	itemOf := func(id string) string {
		return `EXISTS (SELECT 1 FROM items i JOIN projects p ON p.id = i.project_id WHERE i.id = ` + id + ` AND ` + q.item("i", "p") + `)`
	}
	or := []string{
		a + ".id IN " + q.actors(),
		`EXISTS (SELECT 1 FROM project_members pm JOIN projects p ON p.id = pm.project_id
			WHERE pm.actor_id = ` + a + `.id AND ` + q.project("p") + `)`,
		`EXISTS (SELECT 1 FROM items i JOIN projects p ON p.id = i.project_id
			WHERE (i.created_by = ` + a + `.id OR i.assignee_actor_id = ` + a + `.id) AND ` + q.item("i", "p") + `)`,
		`EXISTS (SELECT 1 FROM comments c WHERE (c.author_actor_id = ` + a + `.id OR c.on_behalf_of_actor_id = ` + a + `.id)
			AND ` + itemOf("c.item_id") + `)`,
		`EXISTS (SELECT 1 FROM proposals pr WHERE (pr.proposer_actor_id = ` + a + `.id OR pr.on_behalf_of_actor_id = ` + a + `.id)
			AND ` + q.proposal("pr") + `)`,
		`EXISTS (SELECT 1 FROM events e WHERE (e.actor_id = ` + a + `.id OR e.on_behalf_of_actor_id = ` + a + `.id)
			AND ` + q.eventVisible("e") + `)`,
	}
	return "(" + strings.Join(or, " OR ") + ")"
}

// ListActors returns up to limit actors the viewer can see that match f,
// ordered by display name, then id. A project the viewer can't see gives
// ErrNotFound.
func (db *DB) ListActors(ctx context.Context, v Viewer, f ActorFilter, after *ActorCursor, limit int) ([]Actor, error) {
	if f.ProjectID != "" {
		q := newVisibility(v, f.ProjectID)
		var ok bool
		err := db.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM projects p WHERE p.id = $1 AND `+q.project("p")+`)`, q.args...).Scan(&ok)
		if err != nil {
			return nil, fmt.Errorf("store: list actors: %w", err)
		}
		if !ok {
			return nil, ErrNotFound
		}
	}
	if f.ItemID != "" {
		q := newVisibility(v, f.ItemID)
		var ok bool
		err := db.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM items i JOIN projects p ON p.id = i.project_id WHERE i.id = $1 AND `+q.item("i", "p")+`)`, q.args...).Scan(&ok)
		if err != nil {
			return nil, fmt.Errorf("store: list actors: %w", err)
		}
		if !ok {
			return nil, ErrItemNotFound
		}
	}
	q := newVisibility(v)
	// Contacts are never members of the workspace (specs/requests.md).
	where := []string{q.actor("a"), "a.kind <> 'contact'"}
	if f.Kind != "" {
		where = append(where, "a.kind = "+q.arg(f.Kind))
	}
	if f.IDs != nil {
		where = append(where, "a.id = ANY("+q.arg(f.IDs)+"::uuid[])")
	} else if !f.IncludeDisabled {
		where = append(where, "a.status = 'active'")
	}
	if f.ProjectID != "" {
		where = append(where, "EXISTS (SELECT 1 FROM project_members pm WHERE pm.actor_id = a.id AND pm.project_id = "+q.arg(f.ProjectID)+"::uuid)")
	}
	if f.ItemID != "" {
		where = append(where, "EXISTS (SELECT 1 FROM item_access ia WHERE ia.actor_id = a.id AND ia.item_id = "+q.arg(f.ItemID)+"::uuid)")
	}
	name := foldSQL("a.display_name")
	for _, w := range f.Words {
		where = append(where, name+" ~ "+q.arg(`(^|[^[:alnum:]])`+regexp.QuoteMeta(w)))
	}
	if after != nil {
		where = append(where, "(a.display_name COLLATE \"C\", a.id) > ("+q.arg(after.DisplayName)+", "+q.arg(after.ID)+"::uuid)")
	}
	rows, err := db.pool.Query(ctx, `SELECT a.id::text, a.kind, a.display_name, a.status, a.erased FROM actors a
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY a.display_name COLLATE "C", a.id LIMIT `+q.arg(limit), q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list actors: %w", err)
	}
	actors, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Actor, error) {
		var a Actor
		return a, r.Scan(&a.ID, &a.Kind, &a.DisplayName, &a.Status, &a.Erased)
	})
	if err != nil {
		return nil, fmt.Errorf("store: list actors: %w", err)
	}
	return actors, nil
}
