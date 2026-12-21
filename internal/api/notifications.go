package api

import (
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type notificationListJSON struct {
	Notifications []wire.Notification `json:"notifications"`
	NextCursor    *string             `json:"next_cursor"`
}

type notificationCursor struct {
	CreatedAt time.Time `json:"c"`
	ID        string    `json:"i"`
}

// requirePerson answers 403 permission.denied unless the request is made
// by a human acting for themselves: notifications are only for people
// (specs/notifications.md).
func (a *API) requirePerson(w http.ResponseWriter, r *http.Request) (Principal, bool) {
	p, ok := PrincipalFrom(r.Context())
	if !ok || p.Actor.Kind != "human" || (p.OnBehalfOfID != "" && p.OnBehalfOfID != p.Actor.ID) {
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "permission.denied")
		return p, false
	}
	return p, true
}

// listNotifications is GET /v1/notifications: the caller's notifications,
// newest first.
func (a *API) listNotifications(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requirePerson(w, r)
	if !ok {
		return
	}
	var after notificationCursor
	limit, hasCursor, err := paging(r, &after)
	if err == nil && hasCursor && !isUUID(after.ID) {
		err = errBadCursor
	}
	var unread bool
	switch r.URL.Query().Get("unread") {
	case "", "false":
	case "true":
		unread = true
	default:
		err = errBadPaging
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	var cursor *store.NotificationCursor
	if hasCursor {
		cursor = &store.NotificationCursor{CreatedAt: after.CreatedAt, ID: after.ID}
	}
	ws, _ := WorkspaceFrom(r.Context())
	list, err := ws.DB.ListNotifications(r.Context(), p.Viewer(a.opts.Clock.Now()), unread, cursor, limit+1)
	if err != nil {
		a.internalError(w, r, "list notifications", err)
		return
	}
	out := notificationListJSON{Notifications: []wire.Notification{}}
	if len(list) > limit {
		list = list[:limit]
		last := list[limit-1]
		out.NextCursor = encodeCursor(r, notificationCursor{CreatedAt: last.CreatedAt, ID: last.ID})
	}
	for _, n := range list {
		out.Notifications = append(out.Notifications, wire.FromNotification(ws.ID, n))
	}
	writeJSON(w, http.StatusOK, out)
}

// getUnreadNotificationCount is GET /v1/notifications/unread-count.
func (a *API) getUnreadNotificationCount(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requirePerson(w, r)
	if !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	n, err := ws.DB.CountUnreadNotifications(r.Context(), p.Viewer(a.opts.Clock.Now()))
	if err != nil {
		a.internalError(w, r, "count notifications", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Unread int `json:"unread"`
	}{n})
}

// getNotificationPreferences is GET /v1/notifications/preferences.
func (a *API) getNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requirePerson(w, r)
	if !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	push, err := ws.DB.PushPreferences(r.Context(), p.Actor.ID)
	if err != nil {
		a.internalError(w, r, "read notification preferences", err)
		return
	}
	email, err := ws.DB.EmailPreferences(r.Context(), p.Actor.ID)
	if err != nil {
		a.internalError(w, r, "read notification preferences", err)
		return
	}
	paused, err := ws.DB.PushPausedUntil(r.Context(), p.Actor.ID, a.opts.Clock.Now())
	if err != nil {
		a.internalError(w, r, "read notification preferences", err)
		return
	}
	quiet, err := ws.DB.PushQuietHours(r.Context(), p.Actor.ID)
	if err != nil {
		a.internalError(w, r, "read notification preferences", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Push            map[string]bool   `json:"push"`
		Email           map[string]bool   `json:"email"`
		PushPausedUntil *time.Time        `json:"push_paused_until"`
		PushQuietHours  *store.QuietHours `json:"push_quiet_hours"`
	}{push, email, paused, quiet})
}

// listFavorites is GET /v1/favorites (specs/favorites.md).
func (a *API) listFavorites(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requirePerson(w, r)
	if !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	list, err := ws.DB.ListFavorites(r.Context(), p.Viewer(a.opts.Clock.Now()))
	if err != nil {
		a.internalError(w, r, "list favorites", err)
		return
	}
	out := struct {
		Favorites []favoriteJSON `json:"favorites"`
	}{Favorites: []favoriteJSON{}}
	for _, f := range list {
		out.Favorites = append(out.Favorites, favoriteJSON(f))
	}
	writeJSON(w, http.StatusOK, out)
}

// getPreferences is GET /v1/preferences (specs/preferences.md).
func (a *API) getPreferences(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requirePerson(w, r)
	if !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	prefs, err := ws.DB.GetPreferences(r.Context(), p.Viewer(a.opts.Clock.Now()).ActorID)
	if err != nil {
		a.internalError(w, r, "get preferences", err)
		return
	}
	writeJSON(w, http.StatusOK, prefs)
}

// favoriteJSON is a Favorite on the wire.
type favoriteJSON struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}
