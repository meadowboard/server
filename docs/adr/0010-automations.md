# 10. Automations run as a person's built-in agent through ordinary mutations

Status: accepted

## Context

Teams want simple rules such as "a reply from the customer reopens the request". Meadowboard keeps every write an audited mutation with an actor and an `on_behalf_of`, keeps confidential items from anyone who may not see them, and treats workspace setup as configuration that agents propose in change sets and people apply. Automations have to fit all of that without a second write path or a privileged actor.

## Decision

- Automations are configuration of kind `automation`: they are listed in `GET /v1/config`, described by the configuration schema, and previewed, applied and reverted in change sets like every other kind. They have no endpoints or MCP tools of their own.
- Only workspace owners and admins apply automation mutations, and only people submit them directly. Agents and apps propose them in change sets.
- Each person has their own built-in Automations agent. An automation runs as the agent of the person who last applied a change to it, never its author. So a person is always accountable, nobody can edit an automation into acting with someone else's rights, and every rule about agents acting for their owner holds unchanged.
- Actions run through the ordinary mutation executor, with the agent as actor, the person's current role and the agent's scopes. An automation can do no more than its person could, and it runs only while that person is an active owner or admin.
- The Automations agent has no `confidential:read`, so automations never act on confidential or embargoed items, and such triggers are skipped without a record.
- Triggers are queued in the event's transaction, only for events of item-level mutations that no automation and no import caused. Automations never trigger each other, and bulk effects of configuration changes trigger nothing.
- Action args are the mutations' own args with two whole-value placeholders, `@item` and `@actor`. There is no templating, so nothing an automation writes carries content from another item.
- Delivery is at least once, and every action takes effect at most once through `client_mutation_id`s derived from the event, the automation and the action's position. Editing an automation drops its pending triggers.
- A failed run is recorded on the automation and as an event without item data. Ten consecutive failures switch the automation off.

## Consequences

- Owners and admins see one Automations agent per person who applied an automation, and can stop all of that person's automations by disabling it.
- When a person is demoted or removed, their automations fail visibly until another owner or admin saves them.
- Schedules, conditions beyond a filter, chaining, outbound HTTP and acting on restricted items are left out. Each can be added later without changing this contract.
