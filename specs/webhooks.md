# Webhooks (draft)

Status: draft for maintainer review. Apps receive events by webhook. This file defines how a delivery is made, how it is signed, how a receiver verifies it, and how the signing secret is rotated. Test vectors for verifiers live in `specs/webhooks/test-vectors.json`.

The signature scheme follows the [Standard Webhooks](https://www.standardwebhooks.com/) specification (headers, signed content and secret format), so receivers can also verify deliveries with any library that implements it.

## Subscriptions

An app subscribes through its manifest (`specs/app-manifest.md`): `webhook.url` is the target and `events` lists the event types it wants. A relative `webhook.url` is resolved against the manifest's `base_url`.

- The URL must use `https`. A deployment may allow `http` for local development only.
- The server refuses targets that resolve to loopback, link-local or private addresses unless the deployment explicitly allows them by listing the host in `MB_TRUSTED_APP_HOSTS` (`specs/operations.md`). It checks this on every delivery, not only at install time.
- The subscription is created when the app is installed and removed when it is uninstalled.

## Delivery

Each delivery is one HTTP `POST` carrying exactly one event:

- **Body:** the event envelope from `specs/events.md`, serialised as UTF-8 JSON. The body of a retry is byte-for-byte identical to the first attempt.
- **Visibility:** the event is delivered only if the app may see its subject at delivery time (AGENTS.md rule 8), which includes the scope rules for events in `specs/permissions.md` (Reads). Losing access produces an `access.revoked` event for that app, derived at delivery as described in `specs/events.md`. It is delivered whether or not the manifest's `events` lists it, as long as the app has a webhook, because the app must purge what it holds. An attempt that is retried after the app lost access to the subject is dropped instead.
- **Success:** any `2xx` response within 10 seconds. The response body is ignored. Redirects are not followed and count as a failure.
- **Guarantees:** delivery is at least once and **not ordered**. Receivers deduplicate by `webhook-id`, keeping ids for at least 48 hours since retries reuse the id for about 28 hours (or process idempotently by the `seq` in the verified body), and order by `seq`. A receiver that needs every event in order reads the pull feed (`GET /v1/sync/events?after=<seq>`) and treats webhooks as a wake-up signal.

### Headers

| Header | Value |
|---|---|
| `content-type` | `application/json` |
| `user-agent` | `Meadowboard-Webhooks/1` |
| `webhook-id` | The event `id` (UUIDv7). The same for every attempt of a delivery. For a derived `access.revoked`, which shares the `id` of the event that caused it, it is `<event id>.<subject kind>.<subject id>`, so each one is unique. |
| `webhook-timestamp` | Unix time in whole seconds when this attempt was signed. New for every attempt. |
| `webhook-signature` | One or more space-separated signatures, each `v1,<base64>` (see below). |
| `meadowboard-event-type` | The event `type`, e.g. `item.updated`. |
| `meadowboard-event-seq` | The event `seq`, as a decimal integer. |
| `meadowboard-workspace-id` | The workspace the event belongs to. |
| `meadowboard-delivery-attempt` | `1` for the first attempt, then `2`, `3`, … |

Header names are case-insensitive. The `meadowboard-*` headers duplicate fields of the body for routing; they are not signed, so receivers must take authoritative values from the verified body.

### Retries

A failed attempt (timeout, connection error, non-`2xx` status) is retried after these delays, each with ±20% random jitter: 5 seconds, 5 minutes, 30 minutes, 2 hours, 5 hours, 10 hours, 10 hours. That is eight attempts over about 28 hours. After the last failure the delivery is dropped; the event stays available in the pull feed.

- `410 Gone` disables the subscription immediately; no further attempts are made.
- `429 Too Many Requests` and `503 Service Unavailable` with a `Retry-After` header delay the next attempt until at least that time, if it is later than the scheduled delay, by at most 10 hours. The attempt still counts as one of the eight, and the schedule continues from it.
- A target the server refuses (a private address or a disallowed scheme, see Subscription) and a redirect count as failed attempts.
- If no attempt to a subscription has succeeded for 5 days since its first failed attempt after the last success, the subscription is disabled. A subscription with nothing to deliver is never disabled for failing.

Disabling a subscription emits `app.webhook_disabled` (reason `gone` or `failing`). A workspace admin or the app re-enables it with `POST /v1/apps/{appId}/webhook/enable`, which emits `app.webhook_enabled`. Enabling a subscription that is already enabled does nothing and emits nothing. For an app whose manifest declares no webhook it answers `404` with `app.no_webhook`. Events that occurred while it was disabled are not delivered; the app catches up from the pull feed.

## Signature

### Secret

Each installed app has one signing secret, whether or not its manifest declares a webhook. It signs webhook deliveries, MCP tool calls and declarative UI action posts (`specs/app-manifest.md`). It is 32 random bytes, shown as `whsec_` followed by their standard base64 encoding (with padding), for example `whsec_AAECAwQF…Hh8=`. The HMAC key is the decoded bytes, not the string.

The secret is returned once: in the response to `installApp` and in the response to a rotation. The server stores it encrypted at rest and never returns it again, logs it or puts it in an event.

### Signing

```
signed_content = webhook-id + "." + webhook-timestamp + "." + body
signature      = base64( HMAC-SHA256( key, signed_content ) )
header value   = "v1," + signature
```

`body` is the raw request body exactly as sent. Base64 is the standard alphabet with padding.

### Verifying

A receiver must:

1. Read the raw body before any JSON parsing. Re-serialising the parsed body does not reproduce the signed bytes.
2. Reject the request if `webhook-id`, `webhook-timestamp` or `webhook-signature` is missing, or if `webhook-timestamp` is not a decimal integer.
3. Reject the request if `webhook-timestamp` is more than **300 seconds** before or after its own clock. This is the replay window.
4. Compute the expected signature with each secret it currently accepts.
5. Split `webhook-signature` on spaces. Ignore every entry whose version is not `v1`. Accept the request if any `v1` entry equals an expected signature, comparing in constant time.
6. Deduplicate by `webhook-id`. Keeping ids for the replay window is enough to stop a captured request being replayed; keeping them for 48 hours also drops the retries of a delivery that was processed but not acknowledged in time (test vector "retry of a delivery"). A receiver that cannot keep ids that long handles events idempotently by `seq`.

Otherwise it responds `401` and does nothing. The SDKs (`webhooks` packages) implement exactly these steps and are tested against `specs/webhooks/test-vectors.json`.

## Key rotation

`POST /v1/apps/{appId}/webhook/secret` creates a new secret and returns it, for any installed app. The caller is a workspace admin or the app itself (with its own token).

- The previous secret stays valid for a grace period, `previous_secret_ttl_seconds` in the request (0 to 604800, default 86400). During the grace period every delivery carries two signatures, one per secret, so the receiver can switch at any time.
- Rotating again during a grace period ends the older grace period immediately: at most two secrets are ever valid.
- A `previous_secret_ttl_seconds` of `0` revokes the old secret at once. Use it when a secret has leaked.
- Each rotation emits `app.webhook_secret_rotated`. The event never contains a secret.

Receivers should accept both the old and the new secret until the grace period ends, then drop the old one.
