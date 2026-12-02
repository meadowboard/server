-- Workspace database: agent and app details, OAuth clients and tokens,
-- comments, attachments, app custom fields and proposals.
-- See specs/data-model.md.

CREATE TABLE agents (
    actor_id       uuid PRIMARY KEY REFERENCES actors (id),
    -- The human responsible for the agent.
    owner_actor_id uuid NOT NULL REFERENCES actors (id),
    description    text NOT NULL DEFAULT '',
    autonomy_level text NOT NULL CHECK (autonomy_level IN ('propose', 'auto_low_risk', 'auto')),
    model_hint     text,
    created_at     timestamptz NOT NULL,
    updated_at     timestamptz NOT NULL,
    version        bigint NOT NULL DEFAULT 1
);

CREATE TABLE apps (
    actor_id         uuid PRIMARY KEY REFERENCES actors (id),
    -- The manifest's own id, for example com.example.owncloud-attach.
    app_key          text NOT NULL UNIQUE CHECK (app_key <> ''),
    manifest         jsonb NOT NULL,
    manifest_version integer NOT NULL CHECK (manifest_version >= 1),
    installed_by     uuid NOT NULL REFERENCES actors (id),
    granted_scopes   text[] NOT NULL DEFAULT '{}',
    created_at       timestamptz NOT NULL,
    updated_at       timestamptz NOT NULL,
    version          bigint NOT NULL DEFAULT 1
);

-- Credentials an agent or app uses to get tokens. Only a hash of the
-- secret is stored.
CREATE TABLE oauth_clients (
    id          uuid PRIMARY KEY,
    actor_id    uuid NOT NULL REFERENCES actors (id),
    secret_hash bytea NOT NULL,
    created_at  timestamptz NOT NULL,
    revoked_at  timestamptz
);

CREATE INDEX oauth_clients_actor ON oauth_clients (actor_id);

-- Access tokens for agents and apps. Only a hash of the token is stored.
CREATE TABLE tokens (
    id                    uuid PRIMARY KEY,
    actor_id              uuid NOT NULL REFERENCES actors (id),
    on_behalf_of_actor_id uuid REFERENCES actors (id),
    client_id             uuid REFERENCES oauth_clients (id),
    token_hash            bytea NOT NULL UNIQUE,
    scopes                text[] NOT NULL,
    created_at            timestamptz NOT NULL,
    expires_at            timestamptz NOT NULL,
    revoked_at            timestamptz,
    CHECK (expires_at > created_at)
);

CREATE INDEX tokens_actor ON tokens (actor_id);
CREATE INDEX tokens_expires_at ON tokens (expires_at);

CREATE TABLE comments (
    id                    uuid PRIMARY KEY,
    item_id               uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
    author_actor_id       uuid NOT NULL REFERENCES actors (id),
    on_behalf_of_actor_id uuid NOT NULL REFERENCES actors (id),
    body_md               text NOT NULL CHECK (body_md <> ''),
    edited_at             timestamptz,
    created_at            timestamptz NOT NULL,
    updated_at            timestamptz NOT NULL,
    version               bigint NOT NULL DEFAULT 1
);

CREATE INDEX comments_item ON comments (item_id, created_at);

-- Links to external files. Meadowboard never stores the files themselves.
CREATE TABLE attachments (
    id                  uuid PRIMARY KEY,
    item_id             uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
    source_app_actor_id uuid REFERENCES actors (id),
    url                 text NOT NULL CHECK (url ~ '^https?://'),
    name                text NOT NULL CHECK (name <> ''),
    mime_type           text,
    preview_url         text CHECK (preview_url IS NULL OR preview_url ~ '^https?://'),
    created_by          uuid NOT NULL REFERENCES actors (id),
    created_at          timestamptz NOT NULL
);

CREATE INDEX attachments_item ON attachments (item_id);

-- Custom field values, namespaced by the app that owns them.
CREATE TABLE custom_field_values (
    item_id    uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
    namespace  text NOT NULL CHECK (namespace <> ''),
    key        text NOT NULL CHECK (key <> ''),
    value      jsonb NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (item_id, namespace, key)
);

CREATE TABLE proposals (
    id                    uuid PRIMARY KEY,
    -- NULL when the proposal creates a new item.
    item_id               uuid REFERENCES items (id) ON DELETE CASCADE,
    proposer_actor_id     uuid NOT NULL REFERENCES actors (id),
    on_behalf_of_actor_id uuid NOT NULL REFERENCES actors (id),
    mutation_name         text NOT NULL CHECK (mutation_name <> ''),
    mutation_version      integer NOT NULL CHECK (mutation_version >= 1),
    mutation_args         jsonb NOT NULL,
    evidence              jsonb NOT NULL DEFAULT '{}',
    status                text NOT NULL CHECK (status IN ('open', 'approved', 'rejected', 'superseded', 'conflict')),
    reviewed_by           uuid REFERENCES actors (id),
    reviewed_at           timestamptz,
    created_at            timestamptz NOT NULL,
    updated_at            timestamptz NOT NULL,
    version               bigint NOT NULL DEFAULT 1,
    CHECK ((status IN ('approved', 'rejected')) = (reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL))
);

CREATE INDEX proposals_open ON proposals (created_at) WHERE status = 'open';
CREATE INDEX proposals_item ON proposals (item_id) WHERE item_id IS NOT NULL;
CREATE INDEX proposals_proposer ON proposals (proposer_actor_id);
