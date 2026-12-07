package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"

	"github.com/meadowboard/server/internal/appmanifest"
	"github.com/meadowboard/server/internal/appui"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/webhooks"
)

// AppCaller makes signed calls to apps. *webhooks.Sender implements it.
type AppCaller interface {
	Send(ctx context.Context, req webhooks.Request) (webhooks.Response, error)
}

// maxAppUIAnswer is how much of an app's declarative UI answer is read.
const maxAppUIAnswer = 256 << 10

var appUIActionID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

// appUICall is the body posted to a declarative slot's endpoint.
type appUICall struct {
	Action  *string          `json:"action"`
	Context appUICallContext `json:"context"`
}

type appUICallContext struct {
	Slot      string  `json:"slot"`
	ActionID  *string `json:"action_id"`
	ItemID    *string `json:"item_id"`
	ProjectID *string `json:"project_id"`
	ActorID   string  `json:"actor_id"`
	Locale    string  `json:"locale"`
}

// renderAppUi is POST /v1/apps/{appId}/ui: it calls a declarative slot's
// endpoint for the signed-in person and answers with the cleaned tree
// (specs/app-manifest.md, Declarative UI).
func (a *API) renderAppUi(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	if p.SessionID == "" || p.Actor.Kind != "human" {
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "permission.denied")
		return
	}
	var in struct {
		Slot     string  `json:"slot"`
		ActionID *string `json:"action_id"`
		ItemID   *string `json:"item_id"`
		Action   *string `json:"action"`
	}
	if !a.decodeJSONBody(w, r, &in, false) {
		return
	}
	itemSlot := in.Slot == "item_side_panel" || in.Slot == "item_action"
	switch {
	case in.Slot != "item_side_panel" && in.Slot != "item_action" && in.Slot != "settings_page":
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/slot")
		return
	case (in.ActionID != nil) != (in.Slot == "item_action") || (in.ActionID != nil && !appUIActionID.MatchString(*in.ActionID)):
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/action_id")
		return
	case (in.ItemID != nil) != itemSlot || (in.ItemID != nil && !isUUID(*in.ItemID)):
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/item_id")
		return
	case in.Action != nil && !appUIActionID.MatchString(*in.Action):
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/action")
		return
	}

	ws, _ := WorkspaceFrom(r.Context())
	id := r.PathValue("appId")
	app, ok := a.activeApp(w, r, ws, id)
	if !ok {
		return
	}
	var m struct {
		Locales []string `json:"locales"`
		BaseURL string   `json:"base_url"`
		UI      struct {
			ItemSidePanel *appUISlot  `json:"item_side_panel"`
			ItemActions   []appUISlot `json:"item_actions"`
			SettingsPage  *appUISlot  `json:"settings_page"`
		} `json:"ui"`
	}
	_ = json.Unmarshal(app.Manifest, &m)
	var slot *appUISlot
	switch in.Slot {
	case "item_side_panel":
		slot = m.UI.ItemSidePanel
	case "settings_page":
		slot = m.UI.SettingsPage
	case "item_action":
		for i := range m.UI.ItemActions {
			if m.UI.ItemActions[i].ID == *in.ActionID {
				slot = &m.UI.ItemActions[i]
			}
		}
	}
	if slot == nil || slot.Mode != "declarative" || slot.Endpoint == "" {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "app.ui_not_found")
		return
	}

	now := a.opts.Clock.Now()
	call := appUICall{Action: in.Action, Context: appUICallContext{Slot: in.Slot, ActionID: in.ActionID, ActorID: p.Actor.ID,
		Locale: appmanifest.BestLocale(m.Locales, r.Header.Get("Accept-Language"))}}
	if itemSlot {
		it, err := ws.DB.GetItem(r.Context(), p.Viewer(now), *in.ItemID)
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "item.not_found")
			return
		} else if err != nil {
			a.internalError(w, r, "get item", err)
			return
		}
		call.Context.ItemID, call.Context.ProjectID = &it.ID, &it.ProjectID
	}

	secretList, err := webhooks.AppSecrets(a.opts.SecretKey, ws.ID, app, now)
	if errors.Is(err, webhooks.ErrNoSecret) {
		writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "app.secret_key_missing")
		return
	} else if err != nil {
		a.internalError(w, r, "open app signing secret", err)
		return
	}
	body, err := json.Marshal(call)
	if err != nil {
		a.internalError(w, r, "encode app UI call", err)
		return
	}
	caller := a.opts.AppCalls
	if caller == nil {
		caller = &webhooks.Sender{}
	}
	resp, err := caller.Send(r.Context(), webhooks.Request{URL: appURL(m.BaseURL, slot.Endpoint), ID: a.opts.IDs.NewID().String(),
		Body: body, Secrets: secretList, At: now, ReadLimit: maxAppUIAnswer})
	if err != nil || resp.Status != http.StatusOK || resp.TooLarge {
		writeProblem(w, r, a.opts.Messages, http.StatusBadGateway, "app.ui_failed")
		return
	}
	tree, err := appui.Clean(resp.Body)
	if err != nil {
		writeProblem(w, r, a.opts.Messages, http.StatusBadGateway, "app.ui_failed")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Tree *appui.Node `json:"tree"`
	}{tree})
}

// appUISlot is a UI slot or item action in the stored manifest, as the
// server calls it.
type appUISlot struct {
	Mode     string `json:"mode"`
	Endpoint string `json:"endpoint"`
	ID       string `json:"id"`
}

// activeApp loads an installed app whose actor is active, or answers
// app.not_found.
func (a *API) activeApp(w http.ResponseWriter, r *http.Request, ws Workspace, id string) (store.AppRecord, bool) {
	notFound := func() (store.AppRecord, bool) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "app.not_found")
		return store.AppRecord{}, false
	}
	if !isUUID(id) {
		return notFound()
	}
	app, err := ws.DB.GetInstalledApp(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		return notFound()
	} else if err != nil {
		a.internalError(w, r, "get app", err)
		return store.AppRecord{}, false
	}
	actor, err := ws.DB.GetActor(r.Context(), app.ActorID)
	if errors.Is(err, store.ErrNotFound) {
		return notFound()
	} else if err != nil {
		a.internalError(w, r, "get app actor", err)
		return store.AppRecord{}, false
	}
	if actor.Kind != "app" || actor.Status != "active" {
		return notFound()
	}
	return app, true
}
