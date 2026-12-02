# Mutations and sync protocol (draft)

Status: draft for maintainer review. This is the contract every client (web `sync-core`, later the Kotlin client) implements. The conformance suite in `specs/sync/conformance/` holds the test vectors.

## Mutations

A mutation is a named, versioned intent. Clients never send raw field writes.

```json
{
  "client_mutation_id": "0193…",
  "name": "setStatus",
  "version": 1,
  "args": { "item_id": "0193…", "status_id": "0193…" },
  "base": { "item_version": 41 },
  "issued_at": "2026-12-02T17:50:00Z"
}
```

Mutations: `createItem`, `updateItemFields` (title, body, priority, cycle, parent), `setStatus`, `assign`, `addLabel`/`removeLabel`, `linkItems`/`unlinkItems`, `moveItem` (project or position), `addComment`/`editComment`/`deleteComment`, `addAttachment`/`removeAttachment`, `setConfidential`, `createProposal`, `approveProposal`/`rejectProposal`.

Each mutation has a page (`specs/mutations/<name>.md`) and an args schema (`<Name>Args` in `specs/openapi/v1.yaml`). Together they define its args, required scopes, validation, effects (which events it emits), and its **optimistic client effect**. The client must apply exactly the same effect locally. `specs/mutations/README.md` lists every mutation and the rules they share.

### Server handling

1. Authenticate, then check scopes and per-item permission.
2. Agents and apps without enough autonomy for this mutation get a **proposal** (`proposal.created`) instead of an applied change.
3. Three-way check against `base`. If the fields this mutation touches have changed since `base.item_version`, the server applies the mutation when it is commutative (labels, comments) and otherwise returns `conflict` with the current values.
4. Apply, write the events and outbox rows in one transaction, and return `{ status: "applied" | "proposed" | "conflict" | "rejected", seq, reason_key? }`.

Mutations are idempotent by `client_mutation_id`. Resending one returns the original result.

## Client sync

- **Bootstrap:** `GET /v1/sync/snapshot?scope=<project ids>` returns the current state and `seq`.
- **Stream:** a WebSocket at `/v1/sync/stream?after=<seq>` pushes events in order and presence updates. The HTTP fallback is `GET /v1/sync/events?after=<seq>&limit=`.
- **Send:** mutations go over the socket (or `POST /v1/sync/mutations`) in order. The client keeps a persistent queue and replays it after reconnecting.
- **Reconcile:** when an event carrying the client's own `client_mutation_id` arrives, the optimistic entry is confirmed. When the result is `rejected` or `conflict`, the client rolls the change back and shows the user why (a localised `reason_key`).
- **Purge:** on `access.revoked`, the client deletes the subject and everything under it from the local store.
- **Gaps:** if the server reports that a cursor is too old (log compacted), the client re-bootstraps.

## Local store (web)

SQLite (WASM) in OPFS, falling back to IndexedDB. Tables mirror the subset of the data model the client sees, plus `pending_mutations` and `sync_state` (cursor, scopes).

## Conformance suite

The suite lives in `specs/sync/conformance/`. Each JSON vector holds an initial state, a sequence of local mutations and incoming events (including conflicts, rejections, revocations and reconnect replays), and the expected local state and pending queue. Every client runs all vectors in CI.
