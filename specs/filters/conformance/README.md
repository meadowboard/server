# Filter conformance vectors

Status: draft for maintainer review. Every evaluator of item filters (the server, the web `sync-core`, later the Kotlin client) runs every vector in this directory in CI. The rules are in [`../../filters.md`](../../filters.md); when a vector and the prose disagree, report it as a bug in the specs.

## Format

[`fixture.json`](fixture.json) holds the data every vector is evaluated against: teams, projects (one archived), statuses with their categories, labels, cycles, releases, actors and seven items, some with custom field values (`custom_fields`, as in `Item`). It also gives the moment: `today`, `now`, and `me`, the actor evaluating the filters. The evaluator sees every item, as an owner would; visibility is tested elsewhere.

Every other `*.json` file holds `cases`. Each case has a `name`, a `filter`, and one of:

| Field | The evaluator… |
|---|---|
| `expect` | returns exactly these item ids, in any order. |
| `expect_ordered` | returns exactly these item ids, in this order. The case gives `order_by` (`{field, direction}`), or uses the default order. |
| `invalid` | rejects the filter, reporting this JSON pointer (`""` for the root). `/order_by` means the case's `order_by` is the invalid part. |

`include_archived: true` asks for items of archived projects too.

Evaluators that page their results should also check that paging, for example two items at a time, gives the same answer.

## Adding a vector

Add cases to the file for the area they test, in the same pull request as the rule they test. Change `fixture.json` only when no existing item can show the behaviour, and then check every expectation again.
