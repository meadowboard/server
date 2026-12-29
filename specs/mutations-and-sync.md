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

Mutations: `createItem`, `updateItemFields` (title, body, priority, cycle, release, parent, dates, estimate), `setStatus`, `assign`, `addLabel`/`removeLabel`, `linkItems`/`unlinkItems`, `moveItem` (project or position), `addComment`/`editComment`/`deleteComment`, `addReaction`/`removeReaction`, `resolveComment`/`unresolveComment`, `addAttachment`/`removeAttachment`, `setConfidential`, `createProposal`, `approveProposal`/`rejectProposal`, `reopenProposal`.

Each mutation has a page (`specs/mutations/<name>.md`) and an args schema (`<Name>Args` in `specs/openapi/v1.yaml`). Together they define its args, required scopes, validation, effects (which events it emits), and its **optimistic client effect**. The client must apply exactly the same effect locally. `specs/mutations/README.md` lists every mutation and the rules they share.

### Server handling

1. Authenticate, then check scopes and per-item permission.
2. Agents without enough autonomy for this mutation, and any actor that has `items:propose` but not the write scope, get a **proposal** (`proposal.created`) instead of an applied change.
3. Three-way check against `base`. If someone else changed the fields this mutation touches since `base.item_version`, the server applies the mutation when it is commutative (labels, comments) and otherwise returns `conflict` with the current values.
4. Apply, write the events and outbox rows in one transaction, and return `{ status: "applied" | "proposed" | "conflict" | "rejected", seq, reason_key?, retry_after_seconds? }`.

Mutations are idempotent by `client_mutation_id`. Resending one returns the original result.

## Client sync

- **Bootstrap:** `GET /v1/sync/snapshot?scope=<project ids>` returns the current state and `seq`. The client stores it as **confirmed state** and sets its cursor to `seq`.
- **Stream:** a WebSocket at `/v1/sync/stream?after=<seq>&scope=<project ids>` pushes events in order, mutation results and presence updates, and accepts mutations. The wire format is in `specs/sync/stream.md`. The HTTP fallback is `GET /v1/sync/events?after=<seq>&limit=`.
- **Send:** mutations go over the socket (or `POST /v1/mutations`) in order. The client keeps a persistent queue. After reconnecting it resends, in order, every queued mutation that has no result yet; resending is safe because mutations are idempotent by `client_mutation_id`.
- **Local view:** what the user sees is the confirmed state with the optimistic effect of every queued mutation re-applied on top, in queue order. An effect whose target is missing does nothing. Optimistic effects never change `version`; clients send the confirmed `version` as `base.item_version`, so several queued mutations on one item share a base. The three-way check ignores changes made by the same actor for the same principal, so they never conflict with each other (`specs/mutations/README.md`, Base). Fields only the server can compute (an item's `number`, its final `rank`) stay provisional until confirmed.
- **Events:** an event with `seq` at or below the cursor is ignored. Otherwise it is applied to confirmed state and the cursor moves to its `seq`. Item events carry the item's new `version` (see `specs/events.md`). The client takes `version` from each event, and from the `current` of a `conflict` result, never by counting: it can advance by more than one between the events a viewer receives, when a change the viewer may not see (such as a link to an item it can't see) changes the item.
- **Position:** the stream's `position` message and the feed's `next_after` move the cursor forward past events the client doesn't receive because they are outside its scope (see `specs/sync/stream.md`). The cursor never moves backwards.
- **Confirm:** a queued mutation leaves the queue once the client has applied the last event carrying its `client_mutation_id` that it will receive, or when its result is `applied` and the cursor has reached the result's `seq` (a mutation that changed nothing emits no event). A mutation can produce several events (`moveItem` and `deleteItem` also change the item's children), and they have consecutive `seq`s with no other events between them, so the client knows it has the last one when the next message is not one of them: a later event without that id, the mutation's result, or the end of a pull-feed page that has caught up. Until then the optimistic effect stays, so the moved or deleted item doesn't flicker back between its events. Events about proposals (`proposal.*`) are the exception: they carry the mutation that caused them but never confirm it. When the server turns a mutation into a proposal, `proposal.created` (and any `proposal.superseded` that follows) carries the mutation, and only the `proposed` result settles it, so the user is told it went to review instead of seeing their change disappear without a reason. Likewise an `approveProposal` that conflicts emits `proposal.conflict`, and its `conflict` result rolls it back; `createProposal`, `rejectProposal`, `reopenProposal` and a successful `approveProposal` are confirmed by their `applied` result. A result's `seq` is the last event the mutation produced or, for a mutation that produced none (a no-op, or a `conflict` that emitted nothing), the head of the log when it was answered. Over the stream a result arrives after the mutation's events, so a client that applies messages in order settles a no-op by its result at once (`specs/sync/stream.md`); over `POST /v1/mutations` it waits until its cursor reaches the result's `seq`, which the pull feed's `next_after` guarantees even when the head event is one the client may not see.
- **Roll back:** when the result is `rejected`, `conflict` or `proposed`, the mutation leaves the queue, so its optimistic effect disappears from the local view. A transient answer such as `problem.rate_limited` is the exception: the mutation stays queued and is resent (`specs/mutations/README.md`, Transient answers). The client shows the user why, using the localised `reason_key`; for `conflict` the current server values arrive as events, and the result's `current` holds them too, with the item's `version`.
- **Load:** on `access.granted`, the client loads the subject through the API and adds it to confirmed state (`specs/events.md`, Gaining access).
- **Purge:** on `access.revoked`, the client deletes the subject and everything under it from confirmed state, and discards queued mutations whose args refer to anything it deleted.
- **Gaps:** if the server reports that a cursor is too old (`410` from the events endpoint, or a close code on the socket), the client loads a new snapshot as confirmed state. The queue is kept and re-applied on top.
- **What is synced:** confirmed state holds exactly the tables in `Snapshot`: projects with their statuses, labels, cycles and releases, custom fields (workspace-wide and the projects'), items, item links, comments, attachments and the actors they refer to, plus the workspace-wide teams, saved views and the caller's favourites and preferences. The client keeps them current from `team.*`, `view.*`, `field.*`, `favorites.changed` and `preferences.changed` events. The snapshot holds the actors its rows refer to. When an event refers to an actor the client doesn't have (a new assignee, the author of a comment, the actor of an event), the client fetches it with `GET /v1/actors?id=…` and keeps it; it never has to load a snapshot for that. On `actor.erased` the client replaces the actor it holds with the one in the event, so that the person's name is gone from the device. Everything else is read through the API when it is needed: proposals (`GET /v1/proposals`), project updates (`GET /v1/projects/{projectId}/updates`), documents (`GET /v1/projects/{projectId}/documents`), project links (`GET /v1/projects/{projectId}/links`), worklogs (`GET /v1/items/{itemId}/worklogs`), item templates (`GET /v1/projects/{projectId}/templates`), initiatives (`GET /v1/initiatives`), agents and apps, and audit timelines. Events about those (for example `proposal.created` or `agent.updated`) still arrive on the stream and move the cursor. A client uses them only as a hint to refresh what it shows, never to build local state, because the stream doesn't replay their history after a snapshot.

The conformance vectors in `specs/sync/conformance/` test each of these rules.

## Local store (web)

SQLite (WASM) in OPFS, falling back to IndexedDB. Tables mirror the subset of the data model the client sees, plus `pending_mutations` and `sync_state` (cursor, scopes).

## Conformance suite

The suite lives in `specs/sync/conformance/`. Each JSON vector holds an initial snapshot, a sequence of local mutations, results and incoming events (including conflicts, rejections, revocations, gaps and reconnect replays), and the expected local state, queue and outcomes. Every client runs all vectors in CI. See `specs/sync/conformance/README.md` for the format.
