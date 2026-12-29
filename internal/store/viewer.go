package store

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Viewer is who a read is made for. Every read of workspace content takes
// a Viewer and applies specs/permissions.md in SQL, so nothing outside
// store filters results after the fact.
type Viewer struct {
	ActorID     string    // the actor making the request
	PrincipalID string    // the actor whose authority it uses; ActorID when acting for itself
	Role        string    // owner, admin, member or guest
	Scopes      []string  // nil for sessions, which have every scope
	AllScopes   bool      // true for sessions
	Now         time.Time // the server clock, for embargoes
	// ToolCallerID is set for an app that acts for the caller of one of its
	// tools: the actor that called it. The app then sees what the caller
	// sees, so what only the app itself was added to doesn't count.
	ToolCallerID string
}

// member returns the actor whose memberships and explicit access count
// besides the principal's: the actor, or the caller of the app's tool.
func (v Viewer) member() string {
	if v.ToolCallerID != "" {
		return v.ToolCallerID
	}
	return v.ActorID
}

// ConfidentialRead reports whether the viewer may read restricted items at
// all. Explicit access is still needed for each item.
func (v Viewer) ConfidentialRead() bool {
	return v.AllScopes || slices.Contains(v.Scopes, "confidential:read")
}

// has reports whether the viewer has a scope.
func (v Viewer) has(scope string) bool {
	return v.AllScopes || slices.Contains(v.Scopes, scope)
}

func (v Viewer) principal() string {
	if v.PrincipalID == "" {
		return v.ActorID
	}
	return v.PrincipalID
}

// visibility builds SQL predicates for a viewer. Arguments are appended
// to args and referenced by position.
type visibility struct {
	v    Viewer
	args []any
}

func newVisibility(v Viewer, args ...any) *visibility {
	return &visibility{v: v, args: args}
}

func (q *visibility) arg(a any) string {
	q.args = append(q.args, a)
	return fmt.Sprintf("$%d", len(q.args))
}

func (q *visibility) admin() bool { return q.v.Role == "owner" || q.v.Role == "admin" }

// actors is the SQL list of the viewer's actor (or tool caller) and
// principal.
func (q *visibility) actors() string {
	return "(" + q.arg(q.v.member()) + "::uuid, " + q.arg(q.v.principal()) + "::uuid)"
}

// project returns a predicate that is true when the viewer can see the
// project in column p.
func (q *visibility) project(p string) string {
	if q.v.ActorID == "" {
		return "false"
	}
	if q.admin() {
		return "true"
	}
	or := []string{p + ".visibility = 'public'"}
	if q.v.Role == "member" {
		or = append(or, p+".visibility = 'workspace'")
	}
	or = append(or, "EXISTS (SELECT 1 FROM project_members pm WHERE pm.project_id = "+p+".id AND pm.actor_id IN "+q.actors()+")",
		"EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = "+p+".team_id AND tm.actor_id IN "+q.actors()+")")
	return "(" + strings.Join(or, " OR ") + ")"
}

// item returns a predicate that is true when the viewer can see item i of
// project p.
func (q *visibility) item(i, p string) string {
	unrestricted := "(NOT " + i + ".confidential AND (" + i + ".embargo_until IS NULL OR " + i + ".embargo_until <= " + q.arg(q.v.Now) + "))"
	if !q.v.ConfidentialRead() {
		return "(" + q.project(p) + " AND " + unrestricted + ")"
	}
	return "(" + q.project(p) + " AND (" + unrestricted + " OR " + q.explicit(i) + "))"
}

// explicit returns a predicate that is true when the viewer has explicit
// access to item i (specs/permissions.md#items), whether or not the item
// is restricted. The confidential:read scope is checked separately.
func (q *visibility) explicit(i string) string {
	if q.admin() {
		return "true"
	}
	ids := q.actors()
	return "(" + i + ".created_by IN " + ids +
		" OR " + i + ".assignee_actor_id IN " + ids +
		" OR EXISTS (SELECT 1 FROM item_access ia WHERE ia.item_id = " + i + ".id AND ia.actor_id IN " + ids + "))"
}
