-- Installing apps (specs/apps.md) and their signing secrets and webhook
-- subscriptions (specs/webhooks.md).

-- Where the manifest is fetched from, and when the app was uninstalled. An
-- uninstalled app keeps its row, so that installing it again re-enables the
-- same actor. The pending update and the manifest problem are what
-- App.available_update and App.manifest_problem show.
ALTER TABLE apps
    ADD COLUMN manifest_url text NOT NULL DEFAULT '',
    -- When the app was last installed; null for rows from before this
    -- column, which were installed at created_at.
    ADD COLUMN installed_at timestamptz,
    ADD COLUMN uninstalled_at timestamptz,
    ADD COLUMN available_version text,
    ADD COLUMN available_scopes text[],
    ADD COLUMN manifest_problem text,
    -- The signing secret, sealed with the server's secret key, and the
    -- previous one during a rotation's grace period.
    ADD COLUMN signing_secret_ref text,
    ADD COLUMN previous_signing_secret_ref text,
    ADD COLUMN previous_signing_secret_expires_at timestamptz,
    ADD CONSTRAINT apps_previous_secret CHECK ((previous_signing_secret_ref IS NULL) = (previous_signing_secret_expires_at IS NULL));

-- An app's webhook subscription, while it is installed and its manifest
-- declares a webhook.
CREATE TABLE webhook_subscriptions (
    app_actor_id    uuid PRIMARY KEY REFERENCES apps (actor_id) ON DELETE CASCADE,
    url             text NOT NULL CHECK (url <> ''),
    event_types     text[] NOT NULL DEFAULT '{}',
    enabled         boolean NOT NULL DEFAULT true,
    disabled_reason text CHECK (disabled_reason IN ('gone', 'failing')),
    -- The first failed attempt since the last success, for disabling a
    -- subscription that keeps failing.
    failing_since   timestamptz,
    created_at      timestamptz NOT NULL,
    updated_at      timestamptz NOT NULL,
    CHECK (enabled = (disabled_reason IS NULL))
);
