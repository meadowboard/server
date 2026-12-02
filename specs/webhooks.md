# Webhooks (draft)

Status: draft for maintainer review. Apps receive events by webhook. This file defines how a delivery is made, how it is signed, how a receiver verifies it, and how the signing secret is rotated. Test vectors for verifiers live in `specs/webhooks/test-vectors.json`.

The signature scheme follows the [Standard Webhooks](https://www.standardwebhooks.com/) specification (headers, signed content and secret format), so receivers can also verify deliveries with any library that implements it.

## Subscriptions

An app subscribes through its manifest (`specs/app-manifest.md`): `webhook.url` is the target and `events` lists the event types it wants. A relative `webhook.url` is resolved against the manifest's `base_url`.

- The URL must use `https`. A deployment may allow `http` for local development only.
- The server refuses targets that resolve to loopback, link-local or private addresses unless the deployment explicitly allows them. It checks this on every delivery, not only at install time.
- The subscription is created when the app is installed and removed when it is uninstalled.

## Delivery

Each delivery is one HTTP `POST` carrying exactly one event:

- **Body:** the event envelope from `specs/events.md`, serialised as UTF-8 JSON. The body of a retry is byte-for-byte identical to the first attempt.
- **Visibility:** the event is delivered only if the app may see its subject at delivery time (AGENTS.md rule 8). Losing access produces an `access.revoked` event for that app.
- **Success:** any `2xx` response within 10 seconds. The response body is ignored. Redirects are not followed and count as a failure.
- **Guarantees:** delivery is at least once and **not ordered**. Receivers deduplicate by `webhook-id` and order by `meadowboard-event-seq`. A receiver that needs every event in order reads the pull feed (`GET /v1/sync/events?after=<seq>`) and treats webhooks as a wake-up signal.

### Headers

| Header | Value |
|---|---|
| `content-type` | `application/json` |
| `user-agent` | `Meadowboard-Webhooks/1` |
| `webhook-id` | The event `id` (UUIDv7). The same for every attempt of a delivery. |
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
- `429 Too Many Requests` and `503 Service Unavailable` with a `Retry-After` header delay the next attempt to at least that time, within the schedule above.
- If every delivery to a subscription has failed for 5 days, the subscription is disabled.

Disabling a subscription emits `app.webhook_disabled` (reason `gone` or `failing`). A workspace admin or the app re-enables it with `POST /v1/apps/{appId}/webhook/enable`, which emits `app.webhook_enabled`. Events that occurred while it was disabled are not delivered; the app catches up from the pull feed.

## Signature

### Secret

Each subscription has a signing secret: 32 random bytes, shown as `whsec_` followed by their standard base64 encoding (with padding), for example `whsec_AAECAwQF…Hh8=`. The HMAC key is the decoded bytes, not the string.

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
6. Deduplicate by `webhook-id` for at least the replay window, so a captured request replayed within it is processed once.

Otherwise it responds `401` and does nothing. The SDKs (`webhooks` packages) implement exactly these steps and are tested against `specs/webhooks/test-vectors.json`.

## Key rotation

`POST /v1/apps/{appId}/webhook/secret` creates a new secret and returns it. The caller is a workspace admin or the app itself (with its own token).

- The previous secret stays valid for a grace period, `previous_secret_ttl_seconds` in the request (0 to 604800, default 86400). During the grace period every delivery carries two signatures, one per secret, so the receiver can switch at any time.
- Rotating again during a grace period ends the older grace period immediately: at most two secrets are ever valid.
- A `previous_secret_ttl_seconds` of `0` revokes the old secret at once. Use it when a secret has leaked.
- Each rotation emits `app.webhook_secret_rotated`. The event never contains a secret.

Receivers should accept both the old and the new secret until the grace period ends, then drop the old one.
