# Sync stream (draft)

Status: draft for maintainer review. The WebSocket protocol between a sync client and the server. `specs/mutations-and-sync.md` describes what the client does with what it receives; this file defines the wire format. The message schemas are `SyncClientMessage` and `SyncServerMessage` in `specs/openapi/v1.yaml`.

## Connecting

```
GET /v1/sync/stream?after=<seq>&scope=<project id>,<project id>
Upgrade: websocket
Sec-WebSocket-Protocol: meadowboard.sync.v1
```

- `after` is the client's cursor: the seq of its snapshot or of the last event it applied.
- `scope` lists the projects the client keeps locally, the same as for the snapshot it loaded. To change the scope, the client loads a snapshot for the new scope and reconnects with it.
- Authentication is the session cookie (browsers) or `Authorization: Bearer` (other clients). Tokens never go in the URL.
- The server accepts only the `meadowboard.sync.v1` subprotocol. A future incompatible protocol gets a new name, and the server offers both during a deprecation window.

## What a connection carries

A connection carries the events the caller may see (`specs/permissions.md`) that matter for its `scope`:

- **Inside the scope:** events whose subject belongs to a project in `scope`: the project itself, its statuses, labels, cycles, releases, updates, item templates, intakes, requests (as refresh hints, `specs/requests.md`), documents, links, custom fields and items, and the items' comments, attachments, worklogs, links and proposals.
- **Moves:** an item event goes to the connection when the item's project before or after the event is in `scope`. When an item moves out of the scope, the client deletes it from confirmed state with its comments, attachments and links. When an item moves into the scope from a project outside it, the client doesn't have the item's comments and attachments, so it loads a new snapshot for its scope, keeps its queue, and continues from the snapshot's `seq`.
- **Projects outside the scope:** `project.*` events about visible projects that are not in `scope`, such as `project.created` or `project.member_added` for the caller. The client does not add them to confirmed state. It uses them to refresh its list of projects (`GET /v1/projects`) and may then load a snapshot with a wider scope.
- **Workspace-wide events:** events without a project (`actor.*`, `agent.*`, `app.*`, `team.*`, `initiative.*`, `view.*`, `field.*` for workspace-wide fields, `favorites.changed`, `preferences.changed`, `timer.*` and the like) that the caller may see. `team.*`, `view.*` (for views without a project), `field.*` (for workspace-wide fields), `favorites.changed` and `preferences.changed` update the teams, views and favourites the client keeps; the others are refresh hints, as described in `specs/mutations-and-sync.md`. A `team.*` event can change which projects the caller sees, so a client also refreshes its list of projects on one.
- `access.revoked` for this caller, whatever its subject.

The pull feed (`GET /v1/sync/events`) takes the same optional `scope` parameter with the same meaning. Without `scope` it returns every event the caller may see, which is what apps and agents use.

Because a connection skips events outside its scope, the seq of the last event a client applied can stay behind the server's position. The `position` message tells the client how far the connection has got (see below), and the feed's `next_after` does the same for the pull feed.

Project ids in `scope` that don't exist or that the caller may not see are ignored, exactly as the snapshot ignores them, so neither reveals whether a project exists. A client learns that it lost a project from `access.revoked`, or from the project missing in its next snapshot. At most 100 project ids are allowed.

If the upgrade is refused, the HTTP status says why: `400` for a malformed `after` or `scope` or more than 100 projects, `401` without valid credentials, `403` (`permission.scope_missing`) when the token has neither `projects:read` nor `items:read`, as for the snapshot, `410` when `after` is older than the retained log (the client re-bootstraps).

## Messages

Every message is one JSON text frame with a `type`. Unknown message types are ignored by both sides, so either side can add types in a compatible way.

### Server to client

| `type` | Fields | Meaning |
|---|---|---|
| `ready` | `head_seq`, `heartbeat_seconds` | Sent first. `head_seq` is the latest seq the server has; events after `after` up to it follow. |
| `event` | `event` | One `Event`, in increasing `seq` order, filtered to what the caller may see. Includes `access.revoked` for this caller, derived as described in `specs/events.md`. Several `access.revoked` can share one `seq` and arrive together. |
| `result` | `client_mutation_id`, `result` | The `MutationResult` of a mutation the client sent. |
| `presence` | `presence` | Another viewer's presence on an item (see below). |
| `position` | `seq` | The connection has sent every event up to `seq` that it carries. The client sets its cursor to `seq` if that is higher, then applies the Confirm rule. |
| `pong` | `nonce` | Answer to `ping`. |
| `error` | `reason_key`, `detail` | A fatal problem; the server closes the connection right after with the matching close code. |

Ordering guarantees:

- Events are delivered in `seq` order, without gaps in what the caller may see.
- A `result` is sent only after every event the mutation produced has been sent on this connection. A client that applies messages in order therefore confirms a mutation by its last event (`specs/mutations-and-sync.md`, Confirm) or, for a no-op or a mutation whose only events are about proposals, by its result without waiting.
- Results arrive in the order the mutations were received.
- Right after each `result` with a `seq`, the server sends `position` with at least that `seq`, so a mutation whose events this connection doesn't carry (for example a move to a project outside the scope) is still confirmed. The server also sends `position` when it has skipped events and nothing else was sent for 5 seconds, so the cursor a client reconnects with stays recent.

### Client to server

| `type` | Fields | Meaning |
|---|---|---|
| `mutation` | `mutation` | One `Mutation`. The server processes the mutations of one connection in the order received. |
| `presence` | `item_id`, `state`, `field` | The user's own presence (see below). |
| `ping` | `nonce` | Application-level keepalive, for clients that cannot see WebSocket pings. |

A client may send mutations as soon as the socket is open; it does not need to wait for `ready`.

## Presence

Presence shows who is looking at or editing an item. It is ephemeral: never stored in `events`, never delivered by webhook, and lost on reconnect.

- A client sends `presence` with `state` `viewing` or `editing` (and optionally the `field` being edited, such as `title` or `body_md`) when the user opens or starts editing an item, again at least every 15 seconds while it stays true, and `idle` when the user leaves.
- The server forwards it to every other connection whose caller can see the item, as a `Presence` with the sender's `actor_id` and an `expires_at` 30 seconds later. A presence that is not refreshed expires.
- A client sends at most one presence message per second. The server drops extra messages.

## Keepalive and closing

- The server sends WebSocket ping frames every `heartbeat_seconds` (30 by default). A client that receives nothing for twice that long closes and reconnects.
- After any close other than the codes below, the client reconnects with exponential backoff (1 second doubling to 60 seconds, with ±20% jitter) and `after` set to its cursor, then resends its queue (see `specs/mutations-and-sync.md`).

| Close code | Name | The client… |
|---|---|---|
| `1000` | normal | reconnects only if it still needs the stream. |
| `1012` | service restart | reconnects with backoff. |
| `4000` | `cursor_too_old` | loads a new snapshot, then reconnects. |
| `4001` | `unauthorized` | stops and asks the user to sign in again. |
| `4008` | `rate_limited` | reconnects after at least 60 seconds. |
| `4009` | `protocol_error` | reports a bug; it sent a malformed message. |

## Limits

- A message is at most 1 MiB, the same limit as an HTTP request body. Clients check the size of a mutation before queueing it and refuse a larger one locally with `problem.too_large` (`specs/mutations/README.md`, Size). A larger frame closes the connection with `4009`, since a conforming client never sends one.
- A connection may have at most 100 mutations without a result. Further mutations wait until results arrive (the client holds them in its queue).
- The HTTP fallback is `GET /v1/sync/events?after=<seq>&limit=` for events and `POST /v1/mutations` for mutations, with the same semantics.
