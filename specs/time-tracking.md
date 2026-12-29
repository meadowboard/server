# Time tracking

Status: draft for maintainer review.

The time people, agents and apps spend on items is kept as worklogs: some minutes on one item on one day, with an optional note. [`logWork`](mutations/logWork.md) writes one, [`deleteWorklog`](mutations/deleteWorklog.md) removes one, and `GET /v1/items/{itemId}/worklogs` lists an item's.

## Whose time it is

A worklog names both who logged the time and whose time it is:

| Field | Means |
|---|---|
| `actor_id`, `on_behalf_of_actor_id` | Who wrote the worklog, as for every other change. |
| `spent_by_actor_id` | Who spent the time: `actor_id`, or the principal the actor works for. |

A person's own worklogs name the person in both. An agent has two kinds of time to log. The time it worked itself is its own, and stays apart from the hours of the person it works for. The time that person worked, which they asked it to log ("put two hours on MDW-12 for me"), is the person's. The agent says which with `spent_by` in `logWork`. Nobody can log time as anyone else's.

## Agents

No autonomy level holds back `logWork`: a worklog records time and changes nothing about the item. An agent with `items:write` can therefore log time through the API or MCP even when it has to propose its other changes.
