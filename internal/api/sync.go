package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

const (
	defaultEventLimit = 100
	maxEventLimit     = 1000
)

type eventListJSON struct {
	Events    []wire.Event `json:"events"`
	NextAfter int64        `json:"next_after"`
}

// syncEvents is GET /v1/sync/events: the pull feed. It returns the events
// after a seq that the caller may receive now, in seq order, and the seq
// to pass as after next. Events the caller may not see are skipped, so
// next_after can be past the last returned event.
func (a *API) syncEvents(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	q := r.URL.Query()
	after, err := strconv.ParseInt(q.Get("after"), 10, 64)
	limit := defaultEventLimit
	if s := q.Get("limit"); s != "" && err == nil {
		limit, err = strconv.Atoi(s)
		if err == nil && (limit < 1 || limit > maxEventLimit) {
			err = errBadPaging
		}
	}
	if err != nil || after < 0 {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	if old, err := ws.DB.CursorOlderThan(r.Context(), after, a.replayCutoff()); err != nil {
		a.internalError(w, r, "sync cursor age", err)
		return
	} else if old {
		writeProblem(w, r, a.opts.Messages, http.StatusGone, "problem.cursor_too_old")
		return
	}
	events, next, err := ws.DB.VisibleEventsAfter(r.Context(), p.Viewer(a.opts.Clock.Now()), after, limit)
	if err != nil {
		a.internalError(w, r, "sync events", err)
		return
	}
	out := eventListJSON{Events: make([]wire.Event, 0, len(events)), NextAfter: next}
	for _, e := range events {
		out.Events = append(out.Events, wire.FromEvent(ws.ID, e))
	}
	writeJSON(w, http.StatusOK, out)
}

type snapshotJSON struct {
	Seq         int64             `json:"seq"`
	Projects    []wire.Project    `json:"projects"`
	Statuses    []wire.Status     `json:"statuses"`
	Labels      []wire.Label      `json:"labels"`
	Cycles      []wire.Cycle      `json:"cycles"`
	Releases    []wire.Release    `json:"releases"`
	Fields      []wire.Field      `json:"fields"`
	Teams       []wire.Team       `json:"teams"`
	Views       []wire.View       `json:"views"`
	Favorites   []favoriteJSON    `json:"favorites"`
	Preferences store.Preferences `json:"preferences"`
	Items       []wire.Item       `json:"items"`
	ItemLinks   []wire.ItemLink   `json:"item_links"`
	Comments    []wire.Comment    `json:"comments"`
	Attachments []wire.Attachment `json:"attachments"`
	Actors      []wire.Actor      `json:"actors"`
}

// maxSnapshotScopes bounds how many projects one snapshot may ask for.
const maxSnapshotScopes = 100

// syncSnapshot is GET /v1/sync/snapshot: everything the caller may see in
// the requested projects, and the seq to stream events from. Items need
// items:read and comments comments:read; without them those lists are
// empty. Projects the caller can't see are left out.
func (a *API) syncSnapshot(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	if !p.Has("projects:read") && !p.Has("items:read") {
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "permission.scope_missing")
		return
	}
	var scopes []string
	for _, s := range r.URL.Query()["scope"] {
		scopes = append(scopes, strings.Split(s, ",")...)
	}
	if len(scopes) == 0 || len(scopes) > maxSnapshotScopes {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return
	}
	for _, id := range scopes {
		if !isUUID(id) {
			writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
			return
		}
	}
	ws, _ := WorkspaceFrom(r.Context())
	s, err := ws.DB.TakeSnapshot(r.Context(), p.Viewer(a.opts.Clock.Now()), scopes,
		store.SnapshotOptions{Items: p.Has("items:read"), Comments: p.Has("items:read") && p.Has("comments:read")})
	if err != nil {
		a.internalError(w, r, "sync snapshot", err)
		return
	}
	out := snapshotJSON{Seq: s.Seq, Projects: mapTo(s.Projects, wire.FromProject), Statuses: mapTo(s.Statuses, wire.FromStatus),
		Labels: mapTo(s.Labels, wire.FromLabel), Cycles: mapTo(s.Cycles, wire.FromCycle), Releases: mapTo(s.Releases, wire.FromRelease),
		Fields: mapTo(s.Fields, wire.FromField),
		Teams:  mapTo(s.Teams, wire.FromTeam), Views: mapTo(s.Views, wire.FromView), Favorites: mapTo(s.Favorites, func(f store.Favorite) favoriteJSON { return favoriteJSON(f) }), Preferences: s.Preferences, Items: mapTo(s.Items, wire.FromItem),
		ItemLinks: mapTo(s.ItemLinks, func(l store.ItemLink) wire.ItemLink { return wire.ItemLink(l) }),
		Comments:  mapTo(s.Comments, wire.FromComment), Attachments: mapTo(s.Attachments, wire.FromAttachment),
		Actors: mapTo(s.Actors, func(ac store.Actor) wire.Actor {
			return wire.Actor{ID: ac.ID, Kind: ac.Kind, DisplayName: ac.DisplayName}
		})}
	writeJSON(w, http.StatusOK, out)
}

// mapTo converts every element of in; the result is never nil, so it
// encodes as [] rather than null.
func mapTo[T, U any](in []T, f func(T) U) []U {
	out := make([]U, 0, len(in))
	for _, v := range in {
		out = append(out, f(v))
	}
	return out
}

// defaultReplayWindow is MB_SYNC_REPLAY_DAYS' default (specs/operations.md).
const defaultReplayWindow = 30 * 24 * time.Hour

// replayCutoff is the oldest moment the sync feed replays events from.
func (a *API) replayCutoff() time.Time {
	window := a.opts.ReplayWindow
	if window <= 0 {
		window = defaultReplayWindow
	}
	return a.opts.Clock.Now().Add(-window)
}
