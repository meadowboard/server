package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// AppRecord is an app's installation (specs/apps.md).
type AppRecord struct {
	ActorID       string
	AppKey        string // the manifest id
	Manifest      json.RawMessage
	ManifestURL   string
	GrantedScopes []string
	InstalledAt   time.Time
	Uninstalled   bool
	// AvailableVersion and AvailableScopes describe a newer manifest that
	// needs more scopes; ManifestProblem is the reason_key of the last
	// failed manifest fetch.
	AvailableVersion *string
	AvailableScopes  []string
	ManifestProblem  *string
	// SigningSecretRef is the sealed signing secret; PreviousSecretRef the
	// previous one until PreviousSecretExpiresAt.
	SigningSecretRef        *string
	PreviousSecretRef       *string
	PreviousSecretExpiresAt *time.Time
	Webhook                 *WebhookSubscription
	// Catalogues holds the app's message catalogues by locale, then key.
	Catalogues map[string]map[string]string
}

// WebhookSubscription is an app's webhook subscription.
type WebhookSubscription struct {
	URL            string
	EventTypes     []string
	Enabled        bool
	DisabledReason *string
}

const appColumns = `a.actor_id::text, a.app_key, a.manifest, a.manifest_url, a.granted_scopes, coalesce(a.installed_at, a.created_at),
	a.uninstalled_at IS NOT NULL, a.available_version, a.available_scopes, a.manifest_problem,
	a.signing_secret_ref, a.previous_signing_secret_ref, a.previous_signing_secret_expires_at,
	w.url, w.event_types, w.enabled, w.disabled_reason, a.catalogues`

const appFrom = ` FROM apps a LEFT JOIN webhook_subscriptions w ON w.app_actor_id = a.actor_id `

func scanApp(r pgx.Row) (AppRecord, error) {
	var a AppRecord
	var manifest []byte
	var url *string
	var events []string
	var enabled *bool
	var reason *string
	var catalogues []byte
	err := r.Scan(&a.ActorID, &a.AppKey, &manifest, &a.ManifestURL, &a.GrantedScopes, &a.InstalledAt,
		&a.Uninstalled, &a.AvailableVersion, &a.AvailableScopes, &a.ManifestProblem,
		&a.SigningSecretRef, &a.PreviousSecretRef, &a.PreviousSecretExpiresAt,
		&url, &events, &enabled, &reason, &catalogues)
	if err != nil {
		return AppRecord{}, err
	}
	if len(catalogues) > 0 {
		if err := json.Unmarshal(catalogues, &a.Catalogues); err != nil {
			return AppRecord{}, err
		}
	}
	a.Manifest = manifest
	if url != nil {
		a.Webhook = &WebhookSubscription{URL: *url, EventTypes: events, Enabled: *enabled, DisabledReason: reason}
	}
	return a, nil
}

func getAppRecord(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, where string, args ...any) (AppRecord, error) {
	a, err := scanApp(q.QueryRow(ctx, `SELECT `+appColumns+appFrom+`WHERE `+where, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return AppRecord{}, ErrNotFound
	}
	if err != nil {
		return AppRecord{}, fmt.Errorf("store: get app: %w", err)
	}
	return a, nil
}

// ListInstalledApps returns every installed app, by manifest id.
func (db *DB) ListInstalledApps(ctx context.Context) ([]AppRecord, error) {
	rows, err := db.pool.Query(ctx, `SELECT `+appColumns+appFrom+`WHERE a.uninstalled_at IS NULL ORDER BY a.app_key`)
	if err != nil {
		return nil, fmt.Errorf("store: list apps: %w", err)
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (AppRecord, error) { return scanApp(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list apps: %w", err)
	}
	return list, nil
}

// GetInstalledApp returns an installed app by its actor id, or
// ErrNotFound.
func (db *DB) GetInstalledApp(ctx context.Context, actorID string) (AppRecord, error) {
	return getAppRecord(ctx, db.pool, `a.actor_id = $1 AND a.uninstalled_at IS NULL`, actorID)
}

// LockInstalledApp locks an installed app's row for the transaction, or
// returns ErrNotFound.
func (tx *Tx) LockInstalledApp(ctx context.Context, actorID string) (AppRecord, error) {
	return getAppRecord(ctx, tx.tx, `a.actor_id = $1 AND a.uninstalled_at IS NULL FOR UPDATE OF a`, actorID)
}

// LockAppByKey locks the app with a manifest id, installed or not, or
// returns ErrNotFound.
func (tx *Tx) LockAppByKey(ctx context.Context, appKey string) (AppRecord, error) {
	return getAppRecord(ctx, tx.tx, `a.app_key = $1 FOR UPDATE OF a`, appKey)
}

// ToolPrefixTaken reports whether an installed app other than exceptID
// declares the MCP tool prefix.
func (tx *Tx) ToolPrefixTaken(ctx context.Context, prefix, exceptID string) (bool, error) {
	var taken bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM apps WHERE uninstalled_at IS NULL AND manifest->>'mcp_tool_prefix' = $1
		AND actor_id::text <> $2)`, prefix, exceptID).Scan(&taken)
	if err != nil {
		return false, fmt.Errorf("store: tool prefix taken: %w", err)
	}
	return taken, nil
}

// SaveAppInstallation installs an app: it inserts the app's row, or
// replaces the row of an uninstalled app with the same manifest id. The
// signing secret, webhook subscription and pending update start over.
func (tx *Tx) SaveAppInstallation(ctx context.Context, a AppRecord, installedBy string, at time.Time) error {
	scopes := a.GrantedScopes
	if scopes == nil {
		scopes = []string{}
	}
	var manifestVersion int
	if err := json.Unmarshal(a.Manifest, &struct {
		V *int `json:"manifest_version"`
	}{&manifestVersion}); err != nil || manifestVersion < 1 {
		return fmt.Errorf("store: save app: manifest_version missing")
	}
	_, err := tx.tx.Exec(ctx, `INSERT INTO apps (actor_id, app_key, manifest, manifest_version, installed_by, granted_scopes, created_at, updated_at,
			manifest_url, installed_at, signing_secret_ref, catalogues)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7, $8, $7, $9, $10)
		ON CONFLICT (actor_id) DO UPDATE SET manifest = excluded.manifest, manifest_version = excluded.manifest_version,
			installed_by = excluded.installed_by, granted_scopes = excluded.granted_scopes, updated_at = excluded.updated_at,
			version = apps.version + 1, manifest_url = excluded.manifest_url, installed_at = excluded.installed_at, uninstalled_at = NULL,
			available_version = NULL, available_scopes = NULL, manifest_problem = NULL, signing_secret_ref = excluded.signing_secret_ref,
			previous_signing_secret_ref = NULL, previous_signing_secret_expires_at = NULL, catalogues = excluded.catalogues`,
		a.ActorID, a.AppKey, []byte(a.Manifest), manifestVersion, installedBy, scopes, at, a.ManifestURL, a.SigningSecretRef,
		cataloguesJSON(a.Catalogues))
	if err != nil {
		return fmt.Errorf("store: save app: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `DELETE FROM webhook_subscriptions WHERE app_actor_id = $1`, a.ActorID); err != nil {
		return fmt.Errorf("store: save app: %w", err)
	}
	if a.Webhook == nil {
		return nil
	}
	events := a.Webhook.EventTypes
	if events == nil {
		events = []string{}
	}
	if _, err := tx.tx.Exec(ctx, `INSERT INTO webhook_subscriptions (app_actor_id, url, event_types, enabled, created_at, updated_at)
		VALUES ($1, $2, $3, true, $4, $4)`, a.ActorID, a.Webhook.URL, events, at); err != nil {
		return fmt.Errorf("store: save webhook subscription: %w", err)
	}
	return nil
}

// UninstallApp marks an app uninstalled and removes its signing secrets
// and webhook subscription. Its row stays, so its custom field values
// stay read-only and installing it again re-enables the same actor.
func (tx *Tx) UninstallApp(ctx context.Context, actorID string, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE apps SET uninstalled_at = $2, updated_at = $2, version = version + 1, signing_secret_ref = NULL,
		previous_signing_secret_ref = NULL, previous_signing_secret_expires_at = NULL, available_version = NULL, available_scopes = NULL,
		manifest_problem = NULL WHERE actor_id = $1`, actorID, at); err != nil {
		return fmt.Errorf("store: uninstall app: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `DELETE FROM webhook_subscriptions WHERE app_actor_id = $1`, actorID); err != nil {
		return fmt.Errorf("store: uninstall app: %w", err)
	}
	return nil
}

// SetSigningSecrets replaces an app's signing secret and its previous
// one.
func (tx *Tx) SetSigningSecrets(ctx context.Context, actorID, ref string, previousRef *string, previousExpiresAt *time.Time, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE apps SET signing_secret_ref = $2, previous_signing_secret_ref = $3,
		previous_signing_secret_expires_at = $4, updated_at = $5 WHERE actor_id = $1`, actorID, ref, previousRef, previousExpiresAt, at); err != nil {
		return fmt.Errorf("store: set signing secret: %w", err)
	}
	return nil
}

// EnableWebhook enables an app's disabled webhook subscription and reports
// whether it was disabled.
func (tx *Tx) EnableWebhook(ctx context.Context, actorID string, at time.Time) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `UPDATE webhook_subscriptions SET enabled = true, disabled_reason = NULL, failing_since = NULL, updated_at = $2
		WHERE app_actor_id = $1 AND NOT enabled`, actorID, at)
	if err != nil {
		return false, fmt.Errorf("store: enable webhook: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// DisableWebhook disables an app's enabled webhook subscription for a
// reason (gone or failing) and reports whether it was enabled.
func (tx *Tx) DisableWebhook(ctx context.Context, actorID, reason string, at time.Time) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `UPDATE webhook_subscriptions SET enabled = false, disabled_reason = $2, updated_at = $3
		WHERE app_actor_id = $1 AND enabled`, actorID, reason, at)
	if err != nil {
		return false, fmt.Errorf("store: disable webhook: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// RevokeOAuthGrantsOf revokes every grant that lets an agent or app act
// for someone, with its refresh token. Their access tokens are the
// actor's, which RevokeTokens revokes.
func (tx *Tx) RevokeOAuthGrantsOf(ctx context.Context, actorID string, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE oauth_grants SET revoked_at = coalesce(revoked_at, $2), refresh_token_hash = NULL, refresh_expires_at = NULL
		WHERE actor_id = $1`, actorID, at); err != nil {
		return fmt.Errorf("store: revoke oauth grants: %w", err)
	}
	return nil
}

// WebhookTargetPrefix starts the outbox target of a webhook delivery to an
// app: "webhook:<app actor id>".
const WebhookTargetPrefix = "webhook:"

// WebhookDelivery is a pending delivery of one event to one app.
type WebhookDelivery struct {
	EventSeq int64
	Target   string
	AppID    string
	Attempts int // including this one
}

// ClaimWebhookDeliveries returns up to limit webhook deliveries that are
// due, and leases them until now+lease, so that another server instance
// doesn't send them too. A claimed delivery counts as an attempt.
func (db *DB) ClaimWebhookDeliveries(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]WebhookDelivery, error) {
	rows, err := db.pool.Query(ctx, `WITH due AS (
			SELECT event_seq, target FROM outbox
			WHERE delivered_at IS NULL AND target LIKE '`+WebhookTargetPrefix+`%' AND (next_attempt_at IS NULL OR next_attempt_at <= $1)
			ORDER BY next_attempt_at NULLS FIRST, event_seq
			LIMIT $3 FOR UPDATE SKIP LOCKED
		)
		UPDATE outbox o SET attempts = o.attempts + 1, next_attempt_at = $2
		FROM due WHERE o.event_seq = due.event_seq AND o.target = due.target
		RETURNING o.event_seq, o.target, o.attempts`, now, now.Add(lease), limit)
	if err != nil {
		return nil, fmt.Errorf("store: claim webhook deliveries: %w", err)
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (WebhookDelivery, error) {
		var d WebhookDelivery
		err := r.Scan(&d.EventSeq, &d.Target, &d.Attempts)
		d.AppID = d.Target[len(WebhookTargetPrefix):]
		return d, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: claim webhook deliveries: %w", err)
	}
	slices.SortFunc(list, func(a, b WebhookDelivery) int { return cmp.Compare(a.EventSeq, b.EventSeq) })
	return list, nil
}

// FinishOutboxRow records that a claimed outbox row was delivered (or
// dropped), or is to be tried again at retryAt when done is false.
func (tx *Tx) FinishOutboxRow(ctx context.Context, seq int64, target string, done bool, at, retryAt time.Time) error {
	var err error
	if done {
		_, err = tx.tx.Exec(ctx, `UPDATE outbox SET delivered_at = $3, next_attempt_at = NULL WHERE event_seq = $1 AND target = $2`, seq, target, at)
	} else {
		_, err = tx.tx.Exec(ctx, `UPDATE outbox SET next_attempt_at = $3 WHERE event_seq = $1 AND target = $2 AND delivered_at IS NULL`, seq, target, retryAt)
	}
	if err != nil {
		return fmt.Errorf("store: finish outbox row: %w", err)
	}
	return nil
}

// RecordWebhookAttempt records whether an attempt to an app's subscription
// succeeded, and returns when its current run of failures started (nil
// after a success).
func (tx *Tx) RecordWebhookAttempt(ctx context.Context, appID string, ok bool, at time.Time) (*time.Time, error) {
	var since *time.Time
	err := tx.tx.QueryRow(ctx, `UPDATE webhook_subscriptions SET failing_since = CASE WHEN $2 THEN NULL ELSE coalesce(failing_since, $3) END
		WHERE app_actor_id = $1 RETURNING failing_since`, appID, ok, at).Scan(&since)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: record webhook attempt: %w", err)
	}
	return since, nil
}

// GetEvent returns the event with seq, or ErrNotFound.
func (db *DB) GetEvent(ctx context.Context, seq int64) (Event, error) {
	rows, err := db.pool.Query(ctx, `SELECT `+eventColumns+` FROM events e WHERE e.seq = $1`, seq)
	if err != nil {
		return Event{}, fmt.Errorf("store: get event: %w", err)
	}
	e, err := pgx.CollectExactlyOneRow(rows, scanEvent)
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	if err != nil {
		return Event{}, fmt.Errorf("store: get event: %w", err)
	}
	return e, nil
}

// SetManifestProblem records the reason_key of the last failed manifest
// fetch or of a manifest that was not applied, or clears it with nil.
func (tx *Tx) SetManifestProblem(ctx context.Context, appID string, problem *string, at time.Time) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE apps SET manifest_problem = $2, updated_at = $3 WHERE actor_id = $1`, appID, problem, at); err != nil {
		return fmt.Errorf("store: set manifest problem: %w", err)
	}
	return nil
}

// MergeAppCatalogues stores newly fetched message catalogues of an app,
// replacing those of the same locales and keeping the others.
func (tx *Tx) MergeAppCatalogues(ctx context.Context, appID string, catalogues map[string]map[string]string, at time.Time) error {
	if len(catalogues) == 0 {
		return nil
	}
	if _, err := tx.tx.Exec(ctx, `UPDATE apps SET catalogues = coalesce(catalogues, '{}'::jsonb) || $2::jsonb, updated_at = $3 WHERE actor_id = $1`,
		appID, cataloguesJSON(catalogues), at); err != nil {
		return fmt.Errorf("store: merge app catalogues: %w", err)
	}
	return nil
}

// cataloguesJSON encodes catalogues for the catalogues column; nil stays
// null.
func cataloguesJSON(catalogues map[string]map[string]string) []byte {
	if catalogues == nil {
		return nil
	}
	b, _ := json.Marshal(catalogues)
	return b
}

// SetAvailableUpdate records a newer manifest version that needs more
// scopes, or clears it with a nil version.
func (tx *Tx) SetAvailableUpdate(ctx context.Context, appID string, version *string, addedScopes []string, at time.Time) error {
	if version == nil {
		addedScopes = nil
	} else if addedScopes == nil {
		addedScopes = []string{}
	}
	if _, err := tx.tx.Exec(ctx, `UPDATE apps SET available_version = $2, available_scopes = $3, updated_at = $4 WHERE actor_id = $1`,
		appID, version, addedScopes, at); err != nil {
		return fmt.Errorf("store: set available update: %w", err)
	}
	return nil
}

// ApplyManifest replaces an app's manifest and makes its webhook
// subscription follow it: webhook is nil when the new manifest declares
// none. An existing subscription keeps its enabled state.
func (tx *Tx) ApplyManifest(ctx context.Context, appID string, manifest json.RawMessage, webhook *WebhookSubscription, at time.Time) error {
	var manifestVersion int
	if err := json.Unmarshal(manifest, &struct {
		V *int `json:"manifest_version"`
	}{&manifestVersion}); err != nil || manifestVersion < 1 {
		return fmt.Errorf("store: apply manifest: manifest_version missing")
	}
	if _, err := tx.tx.Exec(ctx, `UPDATE apps SET manifest = $2, manifest_version = $3, updated_at = $4, version = version + 1,
		available_version = NULL, available_scopes = NULL WHERE actor_id = $1`, appID, []byte(manifest), manifestVersion, at); err != nil {
		return fmt.Errorf("store: apply manifest: %w", err)
	}
	var err error
	if webhook == nil {
		_, err = tx.tx.Exec(ctx, `DELETE FROM webhook_subscriptions WHERE app_actor_id = $1`, appID)
	} else {
		events := webhook.EventTypes
		if events == nil {
			events = []string{}
		}
		_, err = tx.tx.Exec(ctx, `INSERT INTO webhook_subscriptions (app_actor_id, url, event_types, enabled, created_at, updated_at)
			VALUES ($1, $2, $3, true, $4, $4)
			ON CONFLICT (app_actor_id) DO UPDATE SET url = excluded.url, event_types = excluded.event_types, updated_at = excluded.updated_at`,
			appID, webhook.URL, events, at)
	}
	if err != nil {
		return fmt.Errorf("store: apply manifest webhook: %w", err)
	}
	return nil
}

// SetGrantedScopes replaces an app's granted scopes.
func (tx *Tx) SetGrantedScopes(ctx context.Context, appID string, scopes []string, at time.Time) error {
	if scopes == nil {
		scopes = []string{}
	}
	if _, err := tx.tx.Exec(ctx, `UPDATE apps SET granted_scopes = $2, updated_at = $3, version = version + 1 WHERE actor_id = $1`,
		appID, scopes, at); err != nil {
		return fmt.Errorf("store: set granted scopes: %w", err)
	}
	return nil
}
