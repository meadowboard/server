---
name: add-mutation
description: Use when adding or changing a Meadowboard mutation (e.g. setStatus, assign): takes it from spec through domain, store, events, API, MCP and tests in one PR.
---

# Add or change a mutation end to end

A mutation is a named, versioned intent (see `specs/mutations-and-sync.md`). One PR carries the spec and the full server implementation. Follow the `test-first` skill at each layer.

## 1. Spec (draft PR, maintainer review required)

- `specs/mutations/<name>.md`: required scopes, validation rules and `reason_key`s, the events it emits, the **optimistic client effect**, and whether it is commutative for the three-way check. Copy the layout of an existing page.
- `specs/openapi/v1.yaml`: the `<Name>Args` schema, a `<Name>Mutation` variant with `x-meadowboard-mutation`, and entries in `MutationName`, the `Mutation` `oneOf` and its discriminator mapping. See `specs/mutations/README.md`.
- Changing an existing mutation's args or effects: bump `version`. Keep the old version working until the next specs minor release.
- New or changed events: also follow the event catalogue in `specs/events.md` (envelope fields, `payload.changes`).
- Add the mutation to the catalogue in `specs/mutations/README.md`.
- Add conformance cases to `specs/sync/conformance/` covering applied, conflict, rejected and replay (same `client_mutation_id`).

## 2. Domain (`internal/domain`)

- A pure function: current state + args + actor → new state + events, or a typed rejection with a `reason_key`.
- No SQL, HTTP, clock or randomness. Inject them.
- Table-driven tests for every validation rule and the conflict check.

## 3. Store (`internal/store`)

- Apply the change, the audit event and the outbox row in **one transaction** through the store's transaction helper.
- Record the actor and `on_behalf_of`.
- Idempotency: look up `client_mutation_id` first and return the stored result.
- Integration test against real Postgres: state, event row and outbox row are all written, or none are.

## 4. Permissions and proposals

- Check scopes and per-item permission before anything else.
- Agents and apps below the autonomy threshold get `proposal.created` instead of an applied change. Test both paths.
- If the mutation touches confidential items, add a test proving nothing leaks to actors without `confidential:read`.

## 5. API and MCP

- `internal/api`: handler validated against the OpenAPI spec, errors as RFC 9457 Problem with `reason_key`.
- Regenerate `internal/apiclient` from the local specs.
- `internal/mcp`: expose it as a tool **only through `internal/apiclient`**. The depguard lint rule must stay green.
- Contract test against the spec; MCP tool test through the client.

## 6. Localisation

- Every new `reason_key` gets an `en` message in `locales/`. No other locales.

## 7. Done

- Run the `verify-before-done` skill.
- PR is a **draft** (spec change), titled `spec: add <name> mutation` or `feat: ...`. The description lists the spec files, the events emitted, and the conformance cases added.
- Note in the PR that `meadowboard/web` sync-core needs the matching optimistic effect after the next specs release.
