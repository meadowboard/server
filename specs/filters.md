# Item filters

Status: draft for maintainer review.

An item filter is a small JSON tree that selects items. Saved views store one, `POST /v1/items/query` evaluates one on the server, and clients that keep local state (the web `sync-core`) evaluate the same filter on their own copy, offline. Every evaluator must give the same answer, so the language is defined here and pinned down by the vectors in [`filters/conformance/`](filters/conformance/README.md). The schema is `ItemFilter` in `openapi/v1.yaml`.

## Shape

A filter is one node. A node is a group or a condition:

```json
{ "all": [
    { "field": "status_category", "op": "in", "value": ["todo", "in_progress"] },
    { "any": [
        { "field": "assignee", "op": "in", "value": ["@me"] },
        { "field": "label", "op": "has_any", "value": ["0193…"] } ] },
    { "not": { "field": "due_on", "op": "is_set" } } ] }
```

| Node | Matches |
|---|---|
| `{"all": [node, …]}` | items that every node matches. An empty `all` matches every item. |
| `{"any": [node, …]}` | items that at least one node matches. An empty `any` matches nothing. |
| `{"not": node}` | items that the node does not match. |
| `{"field": f, "op": o, "value": v}` | items whose field `f` satisfies `o` with `v`. `is_set` and `is_not_set` take no `value`. |

A node has exactly the keys shown; anything else makes the filter invalid.

## Fields and operators

Every field of an item has a value, which may be null. `in` matches when the item's value is one of the listed values, and `not_in` when it is none of them. Lists may contain `null` where the table says so, which stands for "not set": `{"field": "assignee", "op": "in", "value": [null]}` selects unassigned items, and `not_in` with a list without `null` also matches items where the field is not set.

| Field | Item value | Operators | Values |
|---|---|---|---|
| `project` | the item's project | `in`, `not_in` | project ids |
| `team` | the team of the item's project, or null | `in`, `not_in` | team ids, `null` |
| `status` | the status | `in`, `not_in` | status ids |
| `status_category` | the category of the status | `in`, `not_in` | `backlog`, `todo`, `in_progress`, `review`, `done`, `cancelled` |
| `priority` | 0 (none) to 4 (low) | `in`, `not_in` | integers 0–4 |
| `assignee` | the assignee, or null | `in`, `not_in` | actor ids, `"@me"`, `null` |
| `created_by` | the creator | `in`, `not_in` | actor ids, `"@me"` |
| `label` | the set of the item's labels | `has_any`, `has_all`, `has_none` | label ids |
| `cycle` | the cycle, or null | `in`, `not_in` | cycle ids, `null` |
| `release` | the release, or null | `in`, `not_in` | release ids, `null` |
| `parent` | the parent item, or null for a top-level item | `in`, `not_in` | item ids, `null` |
| `start_on`, `due_on` | a date, or null | `before`, `on_or_before`, `after`, `on_or_after`, `is_set`, `is_not_set` | a date |
| `estimate` | an integer, or null | `eq`, `lt`, `lte`, `gt`, `gte`, `is_set`, `is_not_set` | an integer 0–1000 |
| `created_at`, `updated_at` | an instant | `before`, `after` | an instant |
| `status_changed_at` | when the item entered its status; its `created_at` when the item has none (`specs/data-model.md`, Rules) | `before`, `after` | an instant |
| `confidential` | true or false | `eq` | `true`, `false` |
| `field:<key>` | the value of a custom field, or not set | see [Custom fields](#custom-fields) | |

- `has_any` matches when the item has at least one of the labels, `has_all` when it has every one, and `has_none` when it has none of them.
- A comparison (`before`, `after`, `lt` and so on) never matches an item where the field is not set. Use `is_not_set` for those.
- `before` and `after` are strict; `on_or_before` and `on_or_after` include the day itself.
- Ids that don't exist, or that the caller can't see, are allowed. They simply match nothing, so a view keeps working after a label is deleted.
- Lists hold 1–100 values, without repeats.

## Custom fields

`field:<key>` names a custom field defined in the workspace (`fields.md`), by its key: `{"field": "field:severity", "op": "in", "value": ["0193…"]}`. The item's value is what `Item.custom_fields.workspace.<key>` holds, or not set when it holds nothing. The key needn't name an existing field: a filter on an unknown key treats every item as not set.

The operators don't depend on the field's type, so every evaluator can apply a filter without the field definitions. Each operator compares values of one JSON type and never matches a value of another type:

| Operators | Value in the filter | Matches |
|---|---|---|
| `is_set`, `is_not_set` | none | any value / no value |
| `in`, `not_in` | ids (option ids, actor ids), `"@me"`, `null` | a string value equal to one of the ids, compared without case (`select`, `actor`). As for other fields, `null` stands for "not set" and `not_in` also matches items without a value. |
| `has_any`, `has_all`, `has_none` | ids | a list value (`multi_select`), compared without case, as for labels. `has_none` also matches items without a list. |
| `eq` | a string, number or boolean | a value equal to it, of the same JSON type. Numbers compare by value, so `5` equals `5.0`. |
| `lt`, `lte`, `gt`, `gte` | a number | a number value. |
| `before`, `on_or_before`, `after`, `on_or_after` | a date, or a relative date | a string value of the form `YYYY-MM-DD`. |

So `in` never matches a list, `has_any` never matches a single value, and `gt` skips values that are not numbers. The other rules above (list sizes, no repeats, relative values, limits) apply as they are.

## Relative values

A filter is evaluated at a moment, given as two inputs: `today`, a date in the caller's time zone, and `now`, an instant. Saved views use relative values so that they stay current:

| Value | Means |
|---|---|
| `"@me"` | the actor evaluating the filter: the person, or the agent or app making the request. In an automation's trigger it is the actor of the triggering event (`specs/automations.md`). |
| `"@today"`, `"@today+N"`, `"@today-N"` | `today`, or N days after or before it (N is 1–3650). Date fields only. |
| `"@now-Nd"`, `"@now-Nh"` | N days (1–3650) or hours (1–87600) before `now`. Instant fields only. |

Absolute dates are `YYYY-MM-DD`, and absolute instants are RFC 3339 with an offset. `POST /v1/items/query` takes `today` from the request (a client knows its time zone; the server does not) and uses the UTC date when it is left out. `now` is the server clock.

## Limits

A filter is invalid when it nests groups more than 5 deep, holds more than 50 conditions, or breaks any rule above (an unknown field, an operator the field doesn't take, a value of the wrong type). An invalid filter is rejected with `filter.invalid` (`400`), and the problem's `detail` is the JSON pointer of the first node at fault, such as `/all/1` (`""` for the root). Nodes are checked depth first, in document order. A group that nests too deep is reported at the first group past the limit, and too many conditions at the 51st condition. `not`, `all` and `any` each count as one level. Clients reject the same filters before saving them.

## Order

A query or view also has an order: `{"field": f, "direction": "asc" | "desc"}`, ascending by default.

| Field | Orders by |
|---|---|
| `rank` (default) | the item's rank, as on a board |
| `priority` | urgent (1) first in `asc`; items without a priority (0) always come last |
| `due_on`, `start_on`, `estimate` | the value; items without one always come last |
| `created_at`, `updated_at` | the instant |
| `status_changed_at` | the instant the item entered its status, or its `created_at` when it has none; `asc` puts the longest in its status first |
| `number` | the item number within its project |
| `field:<key>` | the item's value of a custom field defined in the workspace, by the rules below |

Ties are broken by item id, ascending, so the order is total and paging is stable. Rank is compared as a byte string.

### Ordering by a custom field

`field:<key>` takes a key of the form `^[a-z][a-z0-9_]{0,31}$`; anything else is rejected like any other unknown order field. The key needn't name an existing field. Like the filter operators, the order doesn't depend on the field's type: it is defined on the JSON value in `Item.custom_fields.workspace.<key>`, so every evaluator gives the same answer without the field definitions, and a view keeps working after a field is archived or across projects whose fields differ. Archived fields' values still order, and a key no item has orders every item by id.

In `asc`, items are ordered by the class of their value, then within the class:

| Class | Values | Within the class |
|---|---|---|
| 1 | numbers | by value, compared as IEEE 754 doubles |
| 2 | strings (`text`, `url`, `date`, and the ids of `select` and `actor`) | by text: the ASCII letters `A`–`Z` are folded to lower case, then strings compare by Unicode code point (the same as by UTF-8 bytes) |
| 3 | booleans | `false`, then `true` |
| 4 | anything else (the lists of `multi_select`) | all equal |
| last | no value | all equal |

- `desc` reverses classes 1–4 and the order within them. Items without a value come last in both directions, as for the built-in fields.
- Ties, including strings that differ only in ASCII case, are broken by item id ascending, in both directions.
- Dates are `YYYY-MM-DD` strings, so text order is date order.
- A `select` field orders by option id, not by the options' order, and `multi_select` and `actor` fields have no meaningful order. Grouping by the field gives option order.

Cursors stay opaque: one carries the last item's sort key and id, and the next page is everything strictly after that position.

## Which items are considered

The filter is applied to the items the caller may see (`permissions.md`). Items in archived projects are left out unless the query asks for them with `include_archived: true`. A view scoped to a team or project adds its scope to the filter ([`views.md`](views.md)).
