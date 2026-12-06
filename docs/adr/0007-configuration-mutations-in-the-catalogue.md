# 7. Configuration mutations are marked in the catalogue

Status: accepted

## Context

An agent that sets up a workspace needs to know which mutations change its configuration (projects, statuses, labels, cycles, releases, teams, views) as opposed to its items, which entity each one configures, and whether its effect can be undone. Grouping configuration changes so they can be reviewed, previewed and reverted together needs the same information on the server.

The mutation catalogue already describes every mutation in `x-meadowboard-mutation` on its `<Name>Mutation` schema (ADR 0002), and the MCP tools and SDKs are generated from it.

## Decision

- `x-meadowboard-mutation` gains an eighth key that is always present, `config`: `null` for mutations that don't change configuration, otherwise `{ kind, op, reversible }`, where `op` is `create`, `update`, `delete` or `member`.
- `reversible` is `false` when the mutation also changes items that an inverse mutation cannot restore, such as `deleteStatus` moving the status's items.
- Workspace membership, invitations, agents, proposals and personal settings are not configuration: they have side effects outside the workspace's setup, such as emails and credentials, or belong to one person.
- The server's spec loader refuses a mutation without the key, so the catalogue can't silently miss one.

## Consequences

- Anything that needs to know about configuration (a served configuration schema, change sets, a configuration version) reads it from the catalogue instead of keeping a second list.
- A new configuration mutation must say whether it is reversible when it is added.
