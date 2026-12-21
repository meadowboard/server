# Insights

Status: draft for maintainer review.

Insights are charts of how a set of items moved over time: how much work was added and finished (burn-up), how much sat in each stage (cumulative flow), and how long finished work took (cycle time). They answer "are we on track for this release?" and "where does work pile up?" without a separate reporting tool.

A chart is computed on the server from the audit log by `POST /v1/insights/series`. Any set of items a [filter](filters.md) can describe can be charted: a cycle, a release, a team, a saved view, or "everything assigned to me". Clients draw the series; they don't need the history themselves.

## Request

| Field | Means |
|---|---|
| `chart` | `burn_up`, `cumulative_flow` or `cycle_time`. Required. |
| `filter` | Which items to chart (specs/filters.md). Default: every item the caller can see. |
| `include_archived` | Include items of archived projects. Default `false`. |
| `from`, `to` | The first and last day charted, inclusive. Required. |
| `interval` | `day` (default) or `week`. |
| `time_zone` | An IANA time zone name, such as `Europe/Prague`, that decides where days begin. Default `UTC`. |
| `today` | The caller's date, for relative values in the filter. Default: today in `time_zone`. |
| `measure` | `count` (default) counts items; `estimate` sums their estimates, with no estimate counting as 0. Cycle time always counts items. |

The range is split into buckets. The first starts on `from`, each is one day or seven days long, and the last ends with `to`, so it may be shorter. A chart has at most 366 buckets. Buckets that start after today are left out.

## Which items are charted

The filter is evaluated once, against the items as they are now, and picks the items to chart: a release's burn-up charts the items in the release today, including those added late, which show up as scope added on the day they were created. An item counts from the moment it was created. Deleted items are not charted.

An item's history is its status over time, read from the `item.created` and `item.updated` events. Each status counts in its category as the status is now; a status that was deleted counts in the category it last had. Estimates are taken as they are now.

At most 10,000 items can be charted at once. A filter that selects more is rejected with `insight.too_many_items` (`422`); narrow it.

## Charts

Each point has the bucket's first day as `date`, and its `values` as listed below. Burn-up and cumulative flow describe the state at the end of the bucket (or now, for the bucket that holds today).

| Chart | Values |
|---|---|
| `burn_up` | `scope`: the items that existed, other than cancelled ones. `completed`: the items in the done category. |
| `cumulative_flow` | `backlog`, `todo`, `in_progress`, `review`, `done`, `cancelled`: the items in each category. |
| `cycle_time` | `completed`: the items completed within the bucket that had been started. `p50_hours`, `p85_hours`: the 50th and 85th percentiles of their cycle times, in hours to one decimal, or `null` when none were completed. |

An item is completed when it last entered the done category, if it is still there. It was started when it first entered the in-progress or review category before that. Items that went straight to done, without being started, have no cycle time and are not counted in `cycle_time`. Percentiles use the nearest-rank method.

## Permissions

Only items the caller may see are charted (`permissions.md`), so two people may see different numbers for the same filter. The endpoint needs the `items:read` scope.
