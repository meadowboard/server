# 11. The MCP server generates the ids of new entities

Status: accepted

## Context

Every mutation that creates an entity takes the new entity's id from the client (`specs/mutations/README.md`, Ids). The rule exists for offline clients: the web client's mutation queue can create an item and then label it, comment on it or link it before the server has confirmed anything, because it already knows the item's id.

MCP tools are generated from the mutations, so a model calling `create_item` or `add_comment` had to send a UUIDv7 of its own. A language model has no random number generator or clock, so it can only imitate one: it may reuse an id from earlier in the conversation, which is rejected as `mutation.id_conflict`, write a string that isn't a valid UUID, which is `mutation.args_invalid`, or write an id of another version, which loses the time ordering UUIDv7 gives (rule 10 in `AGENTS.md`). Prompts had to tell the model to "generate a new UUIDv7".

We considered three ways out:

1. Make the id optional in the API and let the server generate it. This changes every create mutation for every client, and offline clients would lose the ability to refer to an entity before the server confirms it, so they would keep sending ids anyway. Two ways to do one thing, for the benefit of one kind of client.
2. Recognise new-entity ids in the MCP server by name or by their description. Fragile: nothing in the spec says which arg holds the new id, and a renamed description would silently break the tool.
3. Mark the arg in the spec and let the MCP server, which is just another API client, generate the id the way the web client does.

## Decision

- Each mutation that creates an entity under a client-chosen id names that arg in `x-meadowboard-mutation.creates` (`item_id` for `createItem`, `comment_id` for `addComment`, `criterion_id` for `addCriterion` and so on).
- The MCP mutation tool makes that arg optional in its `inputSchema`. When the model leaves it out, the MCP server generates a UUIDv7 before submitting the mutation, as it already does for `client_mutation_id`. A value the model gives is kept.
- The tool's result text names the id (`Applied. seq 18234. New item_id 0193….`), so the model can use it in its next call, for example to add acceptance criteria to the item it just created.
- The API itself doesn't change: every create mutation still requires the id.

## Consequences

- Models can create things over MCP without inventing ids, and prompts no longer mention ids.
- `creates` is a new key in the mutation extension. A test fails when a mutation's args describe a new entity's id that `creates` doesn't name, or when a `create*` mutation has no `creates`, so new mutations can't forget it.
- The id is in the result text, not in `structuredContent`, which stays a plain `MutationResult`. A client that reads only `structuredContent` gets the id only by passing one itself.
- The SDKs can use `creates` later to fill in ids the same way; until then their callers generate ids themselves, which is easy in code.
