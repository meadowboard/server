package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/appmanifest"
	"github.com/meadowboard/server/internal/apps"
	"github.com/meadowboard/server/internal/auth"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/webhooks"
	"github.com/meadowboard/server/internal/wire"
)

// ManifestFetcher fetches app manifests. *appmanifest.Fetcher implements
// it.
type ManifestFetcher interface {
	Fetch(ctx context.Context, url string) ([]byte, error)
}

// Signing secret rotation (specs/webhooks.md, Key rotation).
const (
	defaultPreviousSecretTTL = 86400
	maxPreviousSecretTTL     = 604800
)

type appWebhookJSON struct {
	URL     string `json:"url"`
	Enabled bool   `json:"enabled"`
}

type availableUpdateJSON struct {
	Version     string   `json:"version"`
	AddedScopes []string `json:"added_scopes"`
}

// appJSON is the App schema.
type appJSON struct {
	ID              string               `json:"id"`
	ManifestID      string               `json:"manifest_id"`
	Name            string               `json:"name"`
	Version         string               `json:"version"`
	GrantedScopes   []string             `json:"granted_scopes"`
	InstalledAt     time.Time            `json:"installed_at"`
	Webhook         *appWebhookJSON      `json:"webhook"`
	ManifestURL     string               `json:"manifest_url"`
	AvailableUpdate *availableUpdateJSON `json:"available_update"`
	ManifestProblem *string              `json:"manifest_problem"`
	CustomFields    []appCustomFieldJSON `json:"custom_fields"`
	Locales         []string             `json:"locales"`
	UI              appUIJSON            `json:"ui"`
}

// appSurfaceJSON is the AppUiSurface schema: a UI slot as clients load it.
type appSurfaceJSON struct {
	Mode            string  `json:"mode"`
	URL             *string `json:"url"`
	Size            string  `json:"size"`
	AllowSameOrigin bool    `json:"allow_same_origin"`
}

// appActionJSON is the AppUiAction schema.
type appActionJSON struct {
	appSurfaceJSON
	ID       string `json:"id"`
	LabelKey string `json:"label_key"`
	Label    string `json:"label"`
}

// appAttachmentSourceJSON is App.ui.attachment_source.
type appAttachmentSourceJSON struct {
	LabelKey        string `json:"label_key"`
	Label           string `json:"label"`
	PickerURL       string `json:"picker_url"`
	AllowSameOrigin bool   `json:"allow_same_origin"`
}

// appUIJSON is the AppUi schema.
type appUIJSON struct {
	ItemSidePanel    *appSurfaceJSON          `json:"item_side_panel"`
	ItemActions      []appActionJSON          `json:"item_actions"`
	SettingsPage     *appSurfaceJSON          `json:"settings_page"`
	AttachmentSource *appAttachmentSourceJSON `json:"attachment_source"`
}

// manifestSlot is an AppUiSlot in the stored manifest.
type manifestSlot struct {
	Mode            string `json:"mode"`
	URL             string `json:"url"`
	Size            string `json:"size"`
	AllowSameOrigin bool   `json:"allow_same_origin"`
	ID              string `json:"id"`
	LabelKey        string `json:"label_key"`
}

// appURL resolves an AppUrl (https, or a path relative to base_url).
func appURL(baseURL, ref string) string {
	if strings.HasPrefix(ref, "https://") {
		return ref
	}
	return strings.TrimSuffix(baseURL, "/") + ref
}

// surface is a slot as clients load it: iframe slots get their absolute
// url, declarative ones none, because the server calls their endpoint.
func surface(baseURL string, m manifestSlot) appSurfaceJSON {
	out := appSurfaceJSON{Mode: m.Mode, Size: m.Size, AllowSameOrigin: m.AllowSameOrigin}
	if out.Size == "" {
		out.Size = "medium"
	}
	if m.Mode == "iframe" && m.URL != "" {
		u := appURL(baseURL, m.URL)
		out.URL = &u
	}
	return out
}

type appCustomFieldOptionJSON struct {
	Value    string `json:"value"`
	LabelKey string `json:"label_key"`
	Label    string `json:"label"`
}

// appCustomFieldJSON is a custom field the installed manifest declares.
type appCustomFieldJSON struct {
	Key      string                     `json:"key"`
	Type     string                     `json:"type"`
	LabelKey string                     `json:"label_key"`
	Label    string                     `json:"label"`
	Options  []appCustomFieldOptionJSON `json:"options,omitempty"`
}

// fromAppRecord builds the App resource, with the app's name and field
// labels from its catalogues in the best language for acceptLanguage.
func fromAppRecord(a store.AppRecord, acceptLanguage string) appJSON {
	var m struct {
		Version      string               `json:"version"`
		NameKey      string               `json:"name_key"`
		Locales      []string             `json:"locales"`
		CustomFields []appCustomFieldJSON `json:"custom_fields"`
		BaseURL      string               `json:"base_url"`
		UI           struct {
			ItemSidePanel    *manifestSlot  `json:"item_side_panel"`
			ItemActions      []manifestSlot `json:"item_actions"`
			SettingsPage     *manifestSlot  `json:"settings_page"`
			AttachmentSource *struct {
				LabelKey        string `json:"label_key"`
				PickerURL       string `json:"picker_url"`
				AllowSameOrigin bool   `json:"allow_same_origin"`
			} `json:"attachment_source"`
		} `json:"ui"`
	}
	_ = json.Unmarshal(a.Manifest, &m)
	catalogues := appmanifest.Catalogues(a.Catalogues)
	message := func(key, fallback string) string {
		if msg, ok := catalogues.Message(m.Locales, acceptLanguage, key); ok && strings.TrimSpace(msg) != "" {
			return msg
		}
		return fallback
	}
	out := appJSON{ID: a.ActorID, ManifestID: a.AppKey, Name: message(m.NameKey, a.AppKey), Version: m.Version,
		GrantedScopes: a.GrantedScopes, InstalledAt: a.InstalledAt.UTC(), ManifestURL: a.ManifestURL,
		ManifestProblem: a.ManifestProblem, CustomFields: m.CustomFields}
	if out.CustomFields == nil {
		out.CustomFields = []appCustomFieldJSON{}
	}
	for i, f := range out.CustomFields {
		out.CustomFields[i].Label = message(f.LabelKey, f.Key)
		for j, o := range f.Options {
			f.Options[j].Label = message(o.LabelKey, o.Value)
		}
	}
	if out.GrantedScopes == nil {
		out.GrantedScopes = []string{}
	}
	out.Locales = m.Locales
	if out.Locales == nil {
		out.Locales = []string{}
	}
	out.UI.ItemActions = []appActionJSON{}
	if p := m.UI.ItemSidePanel; p != nil {
		s := surface(m.BaseURL, *p)
		out.UI.ItemSidePanel = &s
	}
	for _, act := range m.UI.ItemActions {
		out.UI.ItemActions = append(out.UI.ItemActions, appActionJSON{appSurfaceJSON: surface(m.BaseURL, act), ID: act.ID, LabelKey: act.LabelKey, Label: message(act.LabelKey, act.ID)})
	}
	if p := m.UI.SettingsPage; p != nil {
		s := surface(m.BaseURL, *p)
		out.UI.SettingsPage = &s
	}
	if src := m.UI.AttachmentSource; src != nil {
		out.UI.AttachmentSource = &appAttachmentSourceJSON{LabelKey: src.LabelKey, Label: message(src.LabelKey, out.Name), PickerURL: appURL(m.BaseURL, src.PickerURL),
			AllowSameOrigin: src.AllowSameOrigin}
	}
	if a.Webhook != nil {
		out.Webhook = &appWebhookJSON{URL: a.Webhook.URL, Enabled: a.Webhook.Enabled}
	}
	if a.AvailableVersion != nil {
		added := a.AvailableScopes
		if added == nil {
			added = []string{}
		}
		out.AvailableUpdate = &availableUpdateJSON{Version: *a.AvailableVersion, AddedScopes: added}
	}
	return out
}

// listApps is GET /v1/apps.
func (a *API) listApps(w http.ResponseWriter, r *http.Request) {
	ws, _ := WorkspaceFrom(r.Context())
	apps, err := ws.DB.ListInstalledApps(r.Context())
	if err != nil {
		a.internalError(w, r, "list apps", err)
		return
	}
	out := struct {
		Apps []appJSON `json:"apps"`
	}{Apps: []appJSON{}}
	for _, app := range apps {
		out.Apps = append(out.Apps, fromAppRecord(app, r.Header.Get("Accept-Language")))
	}
	writeJSON(w, http.StatusOK, out)
}

// getApp is GET /v1/apps/{appId}.
func (a *API) getApp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("appId")
	if !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "app.not_found")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	app, err := ws.DB.GetInstalledApp(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "app.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "get app", err)
		return
	}
	writeJSON(w, http.StatusOK, fromAppRecord(app, r.Header.Get("Accept-Language")))
}

// appEvents appends the events of an app change in one transaction.
type appEvents struct {
	a   *API
	tx  *store.Tx
	p   Principal
	now time.Time
}

func (e appEvents) emit(ctx context.Context, eventType string, subject store.Subject, payload any, visibility string) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = e.tx.AppendEvent(ctx, store.NewEvent{ID: e.a.opts.IDs.NewID().String(), Type: eventType, SchemaVersion: 1,
		ActorID: e.p.Actor.ID, OnBehalfOfID: e.p.OnBehalfOfID, Subject: subject, Payload: raw, Visibility: visibility, OccurredAt: e.now})
	return err
}

func appSubject(id string) store.Subject { return store.Subject{Kind: "app", ID: id} }

// revokeTokens revokes every token of an actor, each with token.revoked.
func (e appEvents) revokeTokens(ctx context.Context, actorID string, keepScopes []string) error {
	ids, err := e.tx.RevokeTokens(ctx, actorID, keepScopes, e.now)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := e.emit(ctx, "token.revoked", store.Subject{Kind: "actor", ID: actorID}, struct {
			TokenID string `json:"token_id"`
		}{id}, store.VisibilityAdmins); err != nil {
			return err
		}
	}
	return nil
}

type appInstallationJSON struct {
	AppID         string                `json:"app_id"`
	WebhookSecret webhookSecretJSON     `json:"webhook_secret"`
	OAuthClient   clientCredentialsJSON `json:"oauth_client"`
}

type webhookSecretJSON struct {
	Secret                  string     `json:"secret"`
	PreviousSecretExpiresAt *time.Time `json:"previous_secret_expires_at"`
}

var errInstallRefused = errors.New("api: install refused")

// fetchManifest fetches and validates an app manifest (specs/apps.md,
// Installing, steps 1 and 2). It writes the problem and reports false when
// the manifest can't be used.
func (a *API) fetchManifest(w http.ResponseWriter, r *http.Request, manifestURL string) (appmanifest.Manifest, []byte, bool) {
	fetcher := a.opts.AppManifests
	if fetcher == nil {
		fetcher = &appmanifest.Fetcher{}
	}
	raw, err := fetcher.Fetch(r.Context(), manifestURL)
	if err != nil {
		if r.Context().Err() == nil {
			writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "app.manifest_unreachable")
		}
		return appmanifest.Manifest{}, nil, false
	}
	catalog, err := spec.Mutations()
	if err != nil {
		a.internalError(w, r, "load specs", err)
		return appmanifest.Manifest{}, nil, false
	}
	m, err := appmanifest.Parse(catalog, raw, manifestURL)
	var invalid *appmanifest.InvalidError
	if errors.As(err, &invalid) {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "app.manifest_invalid", invalid.Detail)
		return appmanifest.Manifest{}, nil, false
	}
	if err != nil {
		a.internalError(w, r, "parse manifest", err)
		return appmanifest.Manifest{}, nil, false
	}
	return m, raw, true
}

// previewAppManifest is POST /v1/apps/manifest-preview (specs/apps.md,
// Previewing): the validated manifest, so an admin sees what an app asks
// for before granting it.
func (a *API) previewAppManifest(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireSessionAdmin(w, r); !ok {
		return
	}
	var in struct {
		ManifestURL string `json:"manifest_url"`
	}
	if !a.decodeJSONBody(w, r, &in, false) {
		return
	}
	if in.ManifestURL == "" || len(in.ManifestURL) > 2048 {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/manifest_url")
		return
	}
	m, raw, ok := a.fetchManifest(w, r, in.ManifestURL)
	if !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	installed, err := ws.DB.ListInstalledApps(r.Context())
	if err != nil {
		a.internalError(w, r, "list apps", err)
		return
	}
	out := struct {
		Manifest       json.RawMessage `json:"manifest"`
		InstalledAppID *string         `json:"installed_app_id"`
	}{Manifest: raw}
	for _, app := range installed {
		if app.AppKey == m.ID {
			out.InstalledAppID = &app.ActorID
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// installApp is POST /v1/apps (specs/apps.md, Installing).
func (a *API) installApp(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireSessionAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		ManifestURL   string   `json:"manifest_url"`
		GrantedScopes []string `json:"granted_scopes"`
	}
	if !a.decodeJSONBody(w, r, &in, false) {
		return
	}
	switch {
	case in.ManifestURL == "" || len(in.ManifestURL) > 2048:
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/manifest_url")
		return
	case in.GrantedScopes == nil:
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/granted_scopes")
		return
	}
	for i, s := range in.GrantedScopes {
		if !slices.Contains(auth.Scopes, s) {
			writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/granted_scopes/"+strconv.Itoa(i))
			return
		}
	}
	if a.opts.SecretKey == nil {
		writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "app.secret_key_missing")
		return
	}
	m, _, ok := a.fetchManifest(w, r, in.ManifestURL)
	if !ok {
		return
	}
	for _, s := range in.GrantedScopes {
		if !slices.Contains(m.Scopes, s) {
			writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "app.scope_not_requested")
			return
		}
	}
	scopes := slices.Compact(slices.Sorted(slices.Values(in.GrantedScopes)))
	catalogues := appmanifest.FetchCatalogues(r.Context(), a.opts.AppManifests, m)

	ws, _ := WorkspaceFrom(r.Context())
	now := a.opts.Clock.Now()
	signingSecret := webhooks.NewSecret()
	clientSecret, err := auth.NewSecret(auth.ClientSecretPrefix)
	if err != nil {
		a.internalError(w, r, "client secret", err)
		return
	}
	out := appInstallationJSON{WebhookSecret: webhookSecretJSON{Secret: signingSecret},
		OAuthClient: clientCredentialsJSON{ClientID: a.opts.IDs.NewID().String(), ClientSecret: clientSecret}}
	var refused string
	err = ws.DB.InTx(r.Context(), func(tx *store.Tx) error {
		e := appEvents{a: a, tx: tx, p: p, now: now}
		existing, err := tx.LockAppByKey(r.Context(), m.ID)
		switch {
		case err == nil && !existing.Uninstalled:
			refused = "app.already_installed"
			return errInstallRefused
		case err == nil:
			out.AppID = existing.ActorID
		case errors.Is(err, store.ErrNotFound):
			out.AppID = a.opts.IDs.NewID().String()
		default:
			return err
		}
		if m.MCPToolPrefix != "" {
			if taken, err := tx.ToolPrefixTaken(r.Context(), m.MCPToolPrefix, out.AppID); err != nil {
				return err
			} else if taken {
				refused = "app.tool_prefix_taken"
				return errInstallRefused
			}
		}
		actorSubject := store.Subject{Kind: "actor", ID: out.AppID}
		if existing.ActorID == "" {
			if err := tx.InsertActor(r.Context(), store.Actor{ID: out.AppID, Kind: "app", DisplayName: m.ID, Status: "active"}, now); err != nil {
				return err
			}
			if err := e.emit(r.Context(), "actor.created", actorSubject, struct {
				Actor wire.Actor `json:"actor"`
			}{wire.Actor{ID: out.AppID, Kind: "app", DisplayName: m.ID}}, ""); err != nil {
				return err
			}
		} else {
			if err := tx.SetActorStatus(r.Context(), out.AppID, "active", now); err != nil {
				return err
			}
			if err := e.emit(r.Context(), "actor.enabled", actorSubject, struct{}{}, ""); err != nil {
				return err
			}
		}
		sealed := a.opts.SecretKey.Seal(signingSecret, webhooks.SecretPurpose(ws.ID, out.AppID))
		rec := store.AppRecord{ActorID: out.AppID, AppKey: m.ID, Manifest: m.Raw, ManifestURL: in.ManifestURL,
			GrantedScopes: scopes, SigningSecretRef: &sealed, Catalogues: catalogues}
		if u := m.WebhookURL(); u != "" {
			rec.Webhook = &store.WebhookSubscription{URL: u, EventTypes: m.Events, Enabled: true}
		}
		if err := tx.SaveAppInstallation(r.Context(), rec, p.Actor.ID, now); err != nil {
			return err
		}
		if err := tx.InsertOAuthClient(r.Context(), store.OAuthClient{ID: out.OAuthClient.ClientID, Kind: "app", ActorID: out.AppID,
			SecretHash: auth.HashSecret(clientSecret)}, now); err != nil {
			return err
		}
		return e.emit(r.Context(), "app.installed", appSubject(out.AppID), struct {
			ManifestID    string   `json:"manifest_id"`
			Version       string   `json:"version"`
			GrantedScopes []string `json:"granted_scopes"`
		}{m.ID, m.Version, scopes}, "")
	})
	if errors.Is(err, errInstallRefused) {
		writeProblem(w, r, a.opts.Messages, http.StatusConflict, refused)
		return
	}
	if err != nil {
		a.internalError(w, r, "install app", err)
		return
	}
	a.streams.notify(ws.ID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, out)
}

// uninstallApp is DELETE /v1/apps/{appId} (specs/apps.md, Uninstalling).
func (a *API) uninstallApp(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireSessionAdmin(w, r)
	if !ok {
		return
	}
	id := r.PathValue("appId")
	if !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "app.not_found")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	now := a.opts.Clock.Now()
	err := ws.DB.InTx(r.Context(), func(tx *store.Tx) error {
		e := appEvents{a: a, tx: tx, p: p, now: now}
		if _, err := tx.LockInstalledApp(r.Context(), id); err != nil {
			return err
		}
		if err := tx.UninstallApp(r.Context(), id, now); err != nil {
			return err
		}
		if err := e.emit(r.Context(), "app.uninstalled", appSubject(id), struct{}{}, ""); err != nil {
			return err
		}
		if err := tx.SetActorStatus(r.Context(), id, "disabled", now); err != nil {
			return err
		}
		if err := e.emit(r.Context(), "actor.disabled", store.Subject{Kind: "actor", ID: id}, struct{}{}, ""); err != nil {
			return err
		}
		if err := tx.RevokeOAuthClients(r.Context(), id, now); err != nil {
			return err
		}
		if err := tx.RevokeOAuthGrantsOf(r.Context(), id, now); err != nil {
			return err
		}
		return e.revokeTokens(r.Context(), id, nil)
	})
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "app.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "uninstall app", err)
		return
	}
	a.streams.notify(ws.ID)
	w.WriteHeader(http.StatusNoContent)
}

// requireAppManager lets a workspace owner or admin with a session, or the
// app itself acting for itself, manage the app's webhook. It answers 404
// for an app that isn't installed and 403 for anyone else.
func (a *API) requireAppManager(w http.ResponseWriter, r *http.Request) (Principal, string, bool) {
	p, _ := PrincipalFrom(r.Context())
	id := r.PathValue("appId")
	if !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "app.not_found")
		return p, "", false
	}
	self := p.Actor.Kind == "app" && p.Actor.ID == id && p.OnBehalfOfID == id
	admin := p.Actor.Kind == "human" && p.AllScopes && (p.Role == "owner" || p.Role == "admin")
	if !self && !admin {
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "permission.denied")
		return p, "", false
	}
	return p, id, true
}

// rotateWebhookSecret is POST /v1/apps/{appId}/webhook/secret
// (specs/webhooks.md, Key rotation).
func (a *API) rotateWebhookSecret(w http.ResponseWriter, r *http.Request) {
	p, id, ok := a.requireAppManager(w, r)
	if !ok {
		return
	}
	var in struct {
		TTL *int `json:"previous_secret_ttl_seconds"`
	}
	if !a.decodeJSONBody(w, r, &in, true) {
		return
	}
	ttl := defaultPreviousSecretTTL
	if in.TTL != nil {
		ttl = *in.TTL
	}
	if ttl < 0 || ttl > maxPreviousSecretTTL {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/previous_secret_ttl_seconds")
		return
	}
	if a.opts.SecretKey == nil {
		writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "app.secret_key_missing")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	now := a.opts.Clock.Now()
	secret := webhooks.NewSecret()
	out := webhookSecretJSON{Secret: secret}
	err := ws.DB.InTx(r.Context(), func(tx *store.Tx) error {
		app, err := tx.LockInstalledApp(r.Context(), id)
		if err != nil {
			return err
		}
		// The current secret becomes the previous one; an older previous
		// one ends now, so at most two are ever valid.
		var prevRef *string
		var prevExpires *time.Time
		if app.SigningSecretRef != nil && ttl > 0 {
			exp := now.Add(time.Duration(ttl) * time.Second).UTC()
			prevRef, prevExpires = app.SigningSecretRef, &exp
		}
		sealed := a.opts.SecretKey.Seal(secret, webhooks.SecretPurpose(ws.ID, id))
		if err := tx.SetSigningSecrets(r.Context(), id, sealed, prevRef, prevExpires, now); err != nil {
			return err
		}
		out.PreviousSecretExpiresAt = prevExpires
		e := appEvents{a: a, tx: tx, p: p, now: now}
		return e.emit(r.Context(), "app.webhook_secret_rotated", appSubject(id), struct {
			PreviousSecretExpiresAt *time.Time `json:"previous_secret_expires_at"`
		}{prevExpires}, "")
	})
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "app.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "rotate signing secret", err)
		return
	}
	a.streams.notify(ws.ID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

var errNoWebhook = errors.New("api: app has no webhook")

// enableWebhook is POST /v1/apps/{appId}/webhook/enable.
func (a *API) enableWebhook(w http.ResponseWriter, r *http.Request) {
	p, id, ok := a.requireAppManager(w, r)
	if !ok {
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	now := a.opts.Clock.Now()
	changed := false
	err := ws.DB.InTx(r.Context(), func(tx *store.Tx) error {
		app, err := tx.LockInstalledApp(r.Context(), id)
		if err != nil {
			return err
		}
		if app.Webhook == nil {
			return errNoWebhook
		}
		if changed, err = tx.EnableWebhook(r.Context(), id, now); err != nil || !changed {
			return err
		}
		e := appEvents{a: a, tx: tx, p: p, now: now}
		return e.emit(r.Context(), "app.webhook_enabled", appSubject(id), struct{}{}, "")
	})
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "app.not_found")
		return
	case errors.Is(err, errNoWebhook):
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "app.no_webhook")
		return
	case err != nil:
		a.internalError(w, r, "enable webhook", err)
		return
	}
	if changed {
		a.streams.notify(ws.ID)
	}
	w.WriteHeader(http.StatusNoContent)
}

// updateApp is POST /v1/apps/{appId}/update (specs/apps.md, Updating and
// Changing scopes).
func (a *API) updateApp(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireSessionAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		GrantedScopes []string `json:"granted_scopes"`
	}
	if !a.decodeJSONBody(w, r, &in, true) {
		return
	}
	for i, s := range in.GrantedScopes {
		if !slices.Contains(auth.Scopes, s) || slices.Contains(in.GrantedScopes[:i], s) {
			writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/granted_scopes/"+strconv.Itoa(i))
			return
		}
	}
	id := r.PathValue("appId")
	if !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "app.not_found")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	err := a.appUpdater().Update(r.Context(), ws.DB, id, apps.Actor{ID: p.Actor.ID, OnBehalfOfID: p.OnBehalfOfID}, in.GrantedScopes)
	var problem *apps.Problem
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "app.not_found")
		return
	case errors.Is(err, apps.ErrScopeNotRequested):
		writeProblem(w, r, a.opts.Messages, http.StatusUnprocessableEntity, "app.scope_not_requested")
		return
	case errors.As(err, &problem):
		a.streams.notify(ws.ID)
		writeProblemDetail(w, r, a.opts.Messages, http.StatusUnprocessableEntity, problem.ReasonKey, problem.Detail)
		return
	case err != nil:
		if r.Context().Err() == nil {
			a.internalError(w, r, "update app", err)
		}
		return
	}
	a.streams.notify(ws.ID)
	app, err := ws.DB.GetInstalledApp(r.Context(), id)
	if err != nil {
		a.internalError(w, r, "get app", err)
		return
	}
	writeJSON(w, http.StatusOK, fromAppRecord(app, r.Header.Get("Accept-Language")))
}

func (a *API) appUpdater() *apps.Updater {
	fetcher := a.opts.AppManifests
	if fetcher == nil {
		fetcher = &appmanifest.Fetcher{}
	}
	return &apps.Updater{Fetcher: fetcher, IDs: a.opts.IDs, Now: a.opts.Clock.Now}
}
