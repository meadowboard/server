# API conventions

Status: draft for maintainer review. Rules that apply to every operation in `specs/openapi/v1.yaml` unless the operation says otherwise.

## Requests

- Request bodies are JSON (`Content-Type: application/json`), encoded as UTF-8. The media type is compared case-insensitively and may carry parameters such as `charset=utf-8`. Another content type gets `415` with `problem.unsupported_media_type`. An operation whose body is optional also accepts a request with no body and no `Content-Type`. A body that isn't valid JSON or valid UTF-8 gets `400` with `problem.bad_request`.
- A request body may be at most 1 MiB. A larger one gets `413` with `problem.too_large`, before the body is read in full.
- Request body schemas reject unknown fields, so a typo is an error rather than a silently ignored field. An unknown field gets `400` with `problem.bad_request` and the field's JSON pointer as `detail` (for example `/bases`). Inside a mutation's `args` or `evidence`, it gets `mutation.args_invalid` instead.
- Ids are lower-case UUID strings. Times are RFC 3339 in UTC with a `Z` suffix, for example `2026-12-02T10:00:00Z`. Times the server sets have millisecond precision; times a client sends are kept to the microsecond. The fraction is written without trailing zeros and left out when it is zero (`10:00:00.5Z`, `10:00:00Z`), so clients parse any number of fractional digits and compare times as instants, not as strings. Dates without a time are `YYYY-MM-DD`.
- `Accept-Language` chooses the language of problem `title`s. Nothing else in an API response is translated: clients translate message keys themselves.

## Lists and pagination

- List operations return a page of results and `next_cursor`, which is `null` on the last page. The few lists that are never long (such as `listApps`) say on the operation that they are not paged. Pass it back as `cursor` to get the next page, with the same filters. A cursor is opaque. Clients never build or parse one.
- `limit` defaults to 50 and is at most 200 unless the operation says otherwise.
- Each list has a fixed, documented order with a unique tie-breaker (usually the id), so paging never skips or repeats an entry that didn't change.
- A cursor stays valid for at least 24 hours. An unknown, malformed or expired cursor, or one used with different filters, gets `400` with `problem.cursor_invalid`.
- The event feed (`GET /v1/sync/events`) pages by `seq` instead, with its own limits, as described in `specs/events.md` (Pull feed).

## Rate limits

Every caller is limited per actor, across all its tokens and sessions on a workspace. Requests without credentials are limited per client IP address.

| Limit | Default | Setting |
|---|---|---|
| Requests | 1200 per minute | `MB_RATE_LIMIT_REQUESTS` |
| Mutations (`POST /v1/mutations` and mutations on the sync socket) | 300 per minute | `MB_RATE_LIMIT_MUTATIONS` |

- The limits are token buckets that refill evenly over the minute, so short bursts are fine.
- Every response carries the `RateLimit-Policy` and `RateLimit` headers (IETF `draft-ietf-httpapi-ratelimit-headers`) for the limit closest to running out.
- A request over a limit gets `429` with `problem.rate_limited` and a `Retry-After` header in seconds, and changes nothing. On the sync socket a mutation over the limit gets a `result` with status `rejected`, the same `reason_key` and `retry_after_seconds`, and the client retries it later with the same `client_mutation_id`. Neither is stored as the mutation's result (`specs/mutations/README.md`, Transient answers).
- Agents are expected to back off: the SDKs and the MCP server retry after `Retry-After`.

## Caching

Responses to authenticated requests carry `Cache-Control: no-store`, because what they contain depends on the caller's permissions. Clients keep their own copy through the sync protocol instead.

## Cross-origin requests

`/v1` sends no CORS headers, so browsers block cross-origin calls. The web client is served from the workspace host itself. Apps call the API from their own servers, or from their iframe through the app bridge, never directly from a browser on another origin.

## Changes and deprecation

- Within `/v1`, changes are additive: new operations, new optional request fields, new response fields, new enum values in responses, and new event types. Clients ignore response fields and event types they don't know.
- An operation or field that will be removed is marked `deprecated: true` in the specs. Its responses carry a `Deprecation` header (RFC 9745) and, once a date is set, a `Sunset` header (RFC 8594). It keeps working for at least six months after it is marked.
