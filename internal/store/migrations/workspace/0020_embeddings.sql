-- Item embeddings for findSimilarItems (specs/model-providers.md,
-- Embeddings and model changes). One per item, from the workspace's
-- embedding model, normalised to unit length so that a dot product is the
-- cosine similarity. They are derived from an item's title and body and
-- can always be computed again, so they are not audited.
CREATE TABLE embeddings (
    item_id      uuid PRIMARY KEY REFERENCES items (id) ON DELETE CASCADE,
    model        text NOT NULL CHECK (model <> ''),
    dimensions   integer NOT NULL CHECK (dimensions > 0),
    vector       real[] NOT NULL CHECK (cardinality(vector) = dimensions),
    -- SHA-256 of the embedded text, so that a change that leaves the
    -- title and body alone doesn't call the provider again.
    content_hash bytea NOT NULL,
    -- The item version the embedding is known to be current for.
    item_version bigint NOT NULL,
    created_at   timestamptz NOT NULL,
    updated_at   timestamptz NOT NULL
);

CREATE INDEX embeddings_model ON embeddings (model, dimensions);
