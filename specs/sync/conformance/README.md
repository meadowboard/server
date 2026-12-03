# Sync conformance suite

Status: draft for maintainer review. Every Meadowboard client that keeps local state (the web `sync-core`, later the Kotlin client) runs every vector in this directory in CI. The rules the vectors test are in `specs/mutations-and-sync.md`; when a vector and the prose disagree, report it as a bug in the specs.

## Format

Each `*.json` file is one vector, described by [`vector.schema.json`](vector.schema.json):

| Field | Meaning |
|---|---|
| `name`, `description` | What the vector tests. |
| `actor_id` | The actor the client is signed in as. Optimistic effects that record an author use it. |
| `snapshot` | The bootstrap snapshot (the `Snapshot` schema in `specs/openapi/v1.yaml`). The client starts with it as confirmed state, an empty queue and a connected socket. |
| `steps` | Run in order. Each step is an object with exactly one key. |

Steps:

| Step | The runner… |
|---|---|
| `local` | issues the mutation (a `Mutation`) as if the user had made the change. The client applies its optimistic effect and queues it; it is sent at once when connected. |
| `result` | delivers the server's result for a mutation (`MutationResult` plus `client_mutation_id`). |

Vectors are transport-neutral: they don't model whether a result came over the stream or from `POST /v1/mutations`, so a result may come before the events of its mutation, which only `POST` can produce. The stream's own ordering guarantees are in `specs/sync/stream.md`.
| `event` | delivers one event from the stream (an `Event`). |
| `disconnect` / `reconnect` | drops the connection, or restores it. |
| `snapshot` | answers a cursor gap with a new snapshot; the client re-bootstraps from it. |
| `expect` | checks the client (see below). |

## Checking an `expect` step

- `cursor`: the seq of the last event the client applied.
- `state`: the local view, table by table, the same tables as the snapshot without `actors`. Rows are matched by `id` (for `item_links` by `from_item_id`, `to_item_id` and `kind`). Each table must hold exactly the expected rows, no more and no fewer. Within a row, only the listed fields are compared; fields left out are provisional (for example the `number` and `rank` of an item the server has not confirmed yet) and may hold anything.
- `pending`: the `client_mutation_id`s still in the queue, in order.
- `sent`: every `client_mutation_id` sent so far, in order, counting resends after a reconnect. Time does not pass in a vector, so a mutation deferred with `retry_after_seconds` is not resent until the next `reconnect`.
- `outcomes`: mutations that left the queue without being applied, in order: `rejected`, `conflict` or `proposed` from a result (with `reason_key` when the server gave one), or `discarded` when the client dropped it after a purge. Clients show these to the user.

The order of rows within a table does not matter.

## Adding a vector

Keep each vector to one behaviour, give it a name in kebab case, and add it in the same pull request as the rule it tests.
