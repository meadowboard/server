-- The workspace's language model providers, one per role
-- (specs/model-providers.md). api_key_ref holds the API key sealed with
-- the deployment's secret key, never in plain text; null when the
-- provider needs no key.
CREATE TABLE model_providers (
    id          uuid PRIMARY KEY,
    role        text NOT NULL UNIQUE CHECK (role IN ('chat', 'embeddings')),
    kind        text NOT NULL CHECK (kind IN ('openai_compatible', 'anthropic')),
    base_url    text NOT NULL CHECK (base_url <> ''),
    model       text NOT NULL CHECK (model <> ''),
    dimensions  integer CHECK (dimensions BETWEEN 1 AND 16000),
    api_key_ref text,
    created_by  uuid NOT NULL REFERENCES actors (id),
    created_at  timestamptz NOT NULL,
    updated_by  uuid NOT NULL REFERENCES actors (id),
    updated_at  timestamptz NOT NULL
);
