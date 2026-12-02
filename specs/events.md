# Events (draft)

Status: draft for maintainer review. Each event type gets a JSON Schema in `specs/events/<type>.json`. This file defines the envelope and the initial catalogue.

## Envelope

```json
{
  "seq": 18234,
  "id": "0193c9e2-…",
  "type": "item.updated",
  "schema_version": 1,
  "workspace_id": "0193…",
  "occurred_at": "2026-12-02T17:50:00Z",
  "actor": { "id": "0193…", "kind": "agent" },
  "on_behalf_of": { "id": "0193…", "kind": "human" },
  "subject": { "kind": "item", "id": "0193…", "project_id": "0193…" },
  "mutation": { "name": "setStatus", "client_mutation_id": "0193…" },
  "payload": { "changes": { "status_id": { "from": "…", "to": "…" } } }
}
```

Rules:
- `seq` is strictly increasing per workspace and is the only cursor. Consumers resume from their last `seq`.
- `payload.changes` holds field-level before/after values. That serves the audit timeline, three-way merge and client sync.
- `mutation` is present when the event came from a named client mutation, so a client can confirm its own optimistic change.
- Events are immutable. Corrections are new events.
- Visibility: an event is delivered only to recipients allowed to see its subject *at delivery time*. Losing access produces a `access.revoked` event for that recipient, and its client purges the subject.
- Additive payload changes don't bump `schema_version`. Breaking changes do, and both versions are served during a deprecation window.

## Initial catalogue

| Type | Subject | Notes |
|---|---|---|
| `project.created` / `.updated` / `.archived` / `.unarchived` | project | `project.created` includes the default statuses |
| `status.created` / `.updated` / `.deleted` | status | subject carries `project_id` |
| `label.created` / `.updated` / `.deleted` | label | `label.deleted` implies removal from every item |
| `cycle.created` / `.updated` / `.deleted` | cycle | `cycle.deleted` implies clearing it on every item |
| `item.created` | item | full snapshot in payload |
| `item.updated` | item | field-level changes |
| `item.deleted` | item | tombstone, no content |
| `item.confidentiality_changed` | item | triggers access recalculation |
| `item.link_added` / `.link_removed` | item | |
| `comment.created` / `.edited` / `.deleted` | comment | |
| `attachment.added` / `.removed` | attachment | link only |
| `proposal.created` / `.approved` / `.rejected` / `.conflict` | proposal | carries evidence and mutation |
| `actor.created` / `.disabled` | actor | humans, agents, apps |
| `token.issued` / `.revoked` | actor | the token's actor; payload has `token_id`, `scopes` and `expires_at`, never the token. Visible to admins only |
| `app.installed` / `.scopes_changed` / `.uninstalled` | app | |
| `app.webhook_secret_rotated` | app | never contains a secret, see `specs/webhooks.md` |
| `app.webhook_disabled` / `.webhook_enabled` | app | `payload.reason`: `gone` \| `failing` \| `manual` |
| `member.added` / `.role_changed` / `.removed` | actor | |
| `access.revoked` | any | per-recipient, drives purge |
| `presence.updated` | item | ephemeral: sent over the socket, never stored in `events` |
