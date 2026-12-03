# 4. Item embeddings in plain arrays

Status: accepted

## Context

`findSimilarItems` compares a query vector with the embeddings of a workspace's items. The data model first named pgvector for the vectors. pgvector is an extension: the official PostgreSQL images and many managed or self-hosted installations don't have it, and the server supports every PostgreSQL major version from 16 up. Workspaces also differ in size by orders of magnitude, and most hold a few thousand items at most.

## Decision

- Vectors are stored as `real[]` in an `embeddings` table, one per item, normalised to unit length when they are stored.
- The similarity query computes the dot product of each visible item's vector with the query in SQL (`unnest` of both arrays), filters and orders by it, and returns only the top results. The permission predicate is the same one every item read uses, so the search can't return an item the caller may not see.
- The SQL stays inside `internal/store` behind `SimilarItems`, so the query can move to pgvector (or another index) later without touching callers.

## Consequences

- No extension is needed, and the feature works on every supported PostgreSQL version and in CI as it is.
- Each search scans every current vector the caller may see. That is fast enough for workspaces of thousands of items; a workspace with hundreds of thousands would need an approximate index. When that becomes real, `SimilarItems` can use pgvector where the extension is available and keep this query as the fallback.
