package api

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/meadowboard/server/internal/push"
	"github.com/meadowboard/server/internal/store"
)

type pushSubscriptionJSON struct {
	ID          string     `json:"id"`
	Channel     string     `json:"channel"`
	DeviceLabel *string    `json:"device_label"`
	CreatedAt   time.Time  `json:"created_at"`
	LastUsedAt  *time.Time `json:"last_used_at"`
}

func fromPushSubscription(s store.PushSubscription) pushSubscriptionJSON {
	out := pushSubscriptionJSON{ID: s.ID, Channel: s.Channel, DeviceLabel: s.DeviceLabel, CreatedAt: s.CreatedAt.UTC()}
	if s.LastUsedAt != nil {
		t := s.LastUsedAt.UTC()
		out.LastUsedAt = &t
	}
	return out
}

// requireSessionPerson answers 403 permission.denied unless a human signed
// in with a session makes the request. Devices are registered only that
// way (specs/notifications.md, Push delivery).
func (a *API) requireSessionPerson(w http.ResponseWriter, r *http.Request) (Principal, bool) {
	p, ok := a.requirePerson(w, r)
	if ok && !p.AllScopes {
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "permission.denied")
		return p, false
	}
	return p, ok
}

// requirePush answers 404 push.not_configured when the deployment has no
// VAPID key.
func (a *API) requirePush(w http.ResponseWriter, r *http.Request) bool {
	if a.opts.VAPID == nil {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "push.not_configured")
		return false
	}
	return true
}

// getVapidPublicKey is GET /v1/push/vapid-public-key.
func (a *API) getVapidPublicKey(w http.ResponseWriter, r *http.Request) {
	if !a.requirePush(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Key string `json:"key"`
	}{a.opts.VAPID.PublicKey()})
}

// createPushSubscription is POST /v1/push-subscriptions.
func (a *API) createPushSubscription(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireSessionPerson(w, r)
	if !ok || !a.requirePush(w, r) {
		return
	}
	var body struct {
		Channel string `json:"channel"`
		WebPush *struct {
			Endpoint       string    `json:"endpoint"`
			ExpirationTime *float64  `json:"expirationTime"`
			Keys           push.Keys `json:"keys"`
		} `json:"web_push"`
		DeviceLabel *string `json:"device_label"`
	}
	if !a.decodeJSONBody(w, r, &body, false) {
		return
	}
	if body.Channel != "web_push" || body.WebPush == nil {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return
	}
	wp := body.WebPush
	u, err := url.Parse(wp.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || len(wp.Endpoint) > 2048 || len(wp.Keys.P256DH) > 200 || len(wp.Keys.Auth) > 100 ||
		(body.DeviceLabel != nil && (len([]rune(*body.DeviceLabel)) > 100 || !validText(*body.DeviceLabel))) {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return
	}
	if err := wp.Keys.Validate(); errors.Is(err, push.ErrInvalidKeys) {
		writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "push.subscription_invalid")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	saved, err := ws.DB.SavePushSubscription(r.Context(), store.PushSubscription{
		ID: a.opts.IDs.NewID().String(), ActorID: p.Actor.ID, Channel: body.Channel, Endpoint: wp.Endpoint,
		P256DH: wp.Keys.P256DH, Auth: wp.Keys.Auth, DeviceLabel: body.DeviceLabel,
	}, a.opts.Clock.Now())
	if err != nil {
		a.internalError(w, r, "save push subscription", err)
		return
	}
	writeJSON(w, http.StatusCreated, fromPushSubscription(saved))
}

// listPushSubscriptions is GET /v1/push-subscriptions.
func (a *API) listPushSubscriptions(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireSessionPerson(w, r)
	if !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	subs, err := ws.DB.ListPushSubscriptions(r.Context(), p.Actor.ID)
	if err != nil {
		a.internalError(w, r, "list push subscriptions", err)
		return
	}
	out := struct {
		Subscriptions []pushSubscriptionJSON `json:"subscriptions"`
	}{[]pushSubscriptionJSON{}}
	for _, s := range subs {
		out.Subscriptions = append(out.Subscriptions, fromPushSubscription(s))
	}
	writeJSON(w, http.StatusOK, out)
}

// deletePushSubscription is DELETE /v1/push-subscriptions/{subscriptionId}.
func (a *API) deletePushSubscription(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireSessionPerson(w, r)
	if !ok {
		return
	}
	id := r.PathValue("subscriptionId")
	ws, _ := WorkspaceFrom(r.Context())
	err := store.ErrNotFound
	if isUUID(id) {
		err = ws.DB.DeletePushSubscription(r.Context(), p.Actor.ID, id)
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "push.subscription_not_found")
	case err != nil:
		a.internalError(w, r, "delete push subscription", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
