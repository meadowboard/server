// Package apps keeps installed apps in step with their manifests
// (specs/apps.md, Updating and Changing scopes).
package apps

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/meadowboard/server/internal/appmanifest"
	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
)

// Fetcher fetches manifests. *appmanifest.Fetcher implements it.
type Fetcher interface {
	Fetch(ctx context.Context, url string) ([]byte, error)
}

// ErrScopeNotRequested means a granted scope isn't in the newest
// manifest's scopes.
var ErrScopeNotRequested = errors.New("apps: scope not requested")

// Problem means the newest manifest couldn't be fetched, doesn't
// validate, or can't be applied. It is recorded as the app's
// manifest_problem.
type Problem struct {
	ReasonKey string
	Detail    string
}

func (p *Problem) Error() string { return "apps: " + p.ReasonKey }

// Actor is who makes the change: an admin, or the app itself for the
// daily refresh.
type Actor struct {
	ID           string
	OnBehalfOfID string
}

// Updater fetches an app's manifest again and applies it.
type Updater struct {
	Fetcher Fetcher
	IDs     domain.IDGenerator
	Now     func() time.Time
}

// installed is what the update needs of a manifest.
type installed struct {
	Version       string   `json:"version"`
	Scopes        []string `json:"scopes"`
	MCPToolPrefix string   `json:"mcp_tool_prefix"`
}

// Update fetches the app's manifest and brings the installation up to
// date. Without granted scopes (nil), a new version that needs no new
// scope is applied, and one that does becomes the app's available
// update. With granted scopes, they become the app's scopes, within the
// newest manifest's scopes, and a pending update is applied.
//
// A manifest that can't be fetched or applied is recorded as the app's
// manifest_problem; without granted scopes Update then returns a
// *Problem. With granted scopes, the scopes are still changed, within the
// installed manifest's scopes.
func (u *Updater) Update(ctx context.Context, db *store.DB, appID string, by Actor, granted []string) error {
	app, err := db.GetInstalledApp(ctx, appID)
	if err != nil {
		return err
	}
	var problem *Problem
	var newest appmanifest.Manifest
	raw, err := u.Fetcher.Fetch(ctx, app.ManifestURL)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		problem = &Problem{ReasonKey: "app.manifest_unreachable"}
	} else {
		cat, err := spec.Mutations()
		if err != nil {
			return err
		}
		newest, err = appmanifest.Parse(cat, raw, app.ManifestURL)
		var invalid *appmanifest.InvalidError
		switch {
		case errors.As(err, &invalid):
			problem = &Problem{ReasonKey: "app.manifest_invalid", Detail: invalid.Detail}
		case err != nil:
			return err
		case newest.ID != app.AppKey:
			problem = &Problem{ReasonKey: "app.manifest_invalid", Detail: "/id"}
		}
	}
	var catalogues appmanifest.Catalogues
	if problem == nil {
		catalogues = appmanifest.FetchCatalogues(ctx, u.Fetcher, newest)
	}

	now := u.Now()
	err = db.InTx(ctx, func(tx *store.Tx) error {
		app, err := tx.LockInstalledApp(ctx, appID)
		if err != nil {
			return err
		}
		var cur installed
		if err := json.Unmarshal(app.Manifest, &cur); err != nil {
			return err
		}
		changed := problem == nil && newest.Version != cur.Version
		if changed && newest.MCPToolPrefix != cur.MCPToolPrefix {
			if cur.MCPToolPrefix != "" {
				problem = &Problem{ReasonKey: "app.tool_prefix_changed"}
			} else if taken, err := tx.ToolPrefixTaken(ctx, newest.MCPToolPrefix, appID); err != nil {
				return err
			} else if taken {
				problem = &Problem{ReasonKey: "app.tool_prefix_taken"}
			}
			changed = problem == nil
		}
		if problem != nil {
			if err := tx.SetManifestProblem(ctx, appID, &problem.ReasonKey, now); err != nil {
				return err
			}
			if granted == nil {
				return nil
			}
		} else if err := tx.SetManifestProblem(ctx, appID, nil, now); err != nil {
			return err
		}

		// The catalogues of the installed manifest follow it.
		if problem == nil && !changed {
			if err := tx.MergeAppCatalogues(ctx, appID, catalogues, now); err != nil {
				return err
			}
		}

		// The scopes the newest usable manifest asks for.
		requested := cur.Scopes
		if problem == nil {
			requested = newest.Scopes
		}
		scopes := app.GrantedScopes
		switch {
		case granted != nil:
			for _, s := range granted {
				if !slices.Contains(requested, s) {
					return ErrScopeNotRequested
				}
			}
			scopes = slices.Compact(slices.Sorted(slices.Values(granted)))
		case changed:
			var added []string
			for _, s := range newest.Scopes {
				if !slices.Contains(cur.Scopes, s) && !slices.Contains(app.GrantedScopes, s) {
					added = append(added, s)
				}
			}
			if len(added) > 0 {
				// Wait for an admin to grant them.
				return tx.SetAvailableUpdate(ctx, appID, &newest.Version, slices.Sorted(slices.Values(added)), now)
			}
			// A scope the new manifest no longer asks for goes.
			scopes = slices.DeleteFunc(slices.Clone(app.GrantedScopes), func(s string) bool { return !slices.Contains(newest.Scopes, s) })
		case problem == nil:
			// The installed manifest is current.
			if err := tx.SetAvailableUpdate(ctx, appID, nil, nil, now); err != nil {
				return err
			}
		}

		e := emitter{tx: tx, ids: u.IDs, by: by, now: now, appID: appID}
		if changed {
			var webhook *store.WebhookSubscription
			if url := newest.WebhookURL(); url != "" {
				webhook = &store.WebhookSubscription{URL: url, EventTypes: newest.Events}
			}
			if err := tx.ApplyManifest(ctx, appID, newest.Raw, webhook, now); err != nil {
				return err
			}
			if err := tx.MergeAppCatalogues(ctx, appID, catalogues, now); err != nil {
				return err
			}
			if err := e.emit(ctx, "app.updated", store.Subject{Kind: "app", ID: appID}, map[string]any{
				"changes": map[string]any{"version": map[string]string{"from": cur.Version, "to": newest.Version}}}, ""); err != nil {
				return err
			}
		}
		if scopes == nil {
			scopes = []string{}
		}
		if slices.Equal(scopes, app.GrantedScopes) || (len(scopes) == 0 && len(app.GrantedScopes) == 0) {
			return nil
		}
		if err := tx.SetGrantedScopes(ctx, appID, scopes, now); err != nil {
			return err
		}
		from := app.GrantedScopes
		if from == nil {
			from = []string{}
		}
		if err := e.emit(ctx, "app.scopes_changed", store.Subject{Kind: "app", ID: appID}, map[string]any{
			"changes": map[string]any{"granted_scopes": map[string][]string{"from": from, "to": scopes}}}, ""); err != nil {
			return err
		}
		// Removing a scope revokes every token that carries it.
		revoked, err := tx.RevokeTokens(ctx, appID, scopes, now)
		if err != nil {
			return err
		}
		for _, id := range revoked {
			if err := e.emit(ctx, "token.revoked", store.Subject{Kind: "actor", ID: appID}, map[string]string{"token_id": id}, store.VisibilityAdmins); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if problem != nil && granted == nil {
		return problem
	}
	return nil
}

type emitter struct {
	tx    *store.Tx
	ids   domain.IDGenerator
	by    Actor
	now   time.Time
	appID string
}

func (e emitter) emit(ctx context.Context, eventType string, subject store.Subject, payload any, visibility string) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = e.tx.AppendEvent(ctx, store.NewEvent{ID: e.ids.NewID().String(), Type: eventType, SchemaVersion: 1,
		ActorID: e.by.ID, OnBehalfOfID: e.by.OnBehalfOfID, Subject: subject, Payload: raw, Visibility: visibility, OccurredAt: e.now})
	return err
}
