# Support pages (draft)

Status: draft for maintainer review.

People outside the workspace reach an [intake](intakes.md) through its support page, `/support/<key>` on the workspace host, and read their [requests](requests.md) there. They sign in as a [contact](requests.md#contacts), which is separate from signing in as a member: a contact has its own code, its own session and its own cookie, and a contact's session works only for the endpoints under `/v1/support/`. It never reaches the rest of `/v1`, `/mcp` or the sync stream, and a member's session or token doesn't reach `/v1/support/` as a contact.

Every endpoint below needs no credentials unless it says otherwise, and is rate limited per client IP address like other requests without credentials (`429` with `auth.rate_limited`).

## The intake's page

`GET /v1/support/intakes/{key}` (`getSupportIntake`) returns what the page shows before someone writes: the intake's `key`, `name`, `kind`, `description_md` and `accepting`. Nothing else about the intake or its project is shown. An unknown key gets `404` with `intake.not_found`.

## Signing in

A contact signs in with a code sent to their address, the same way members sign in with email codes (`specs/auth.md`, Email codes):

1. `POST /v1/support/email-code` with `{ "email": "…" }`. The server always answers `202` with an empty body.
2. `POST /v1/support/email-code/verify` with `{ "email": "…", "code": "…" }` signs in. It answers `200` with the [signed-in contact](#the-signed-in-contact) and sets the `mb_contact` cookie.

- A code is sent when the workspace has an intake that accepts submissions, or the address already belongs to a contact. It is never sent to a blocked contact.
- Codes have the format, lifetime, guess limit and matching rules of member sign-in codes: 8 Crockford base32 characters, valid for 10 minutes, one sign-in and at most 5 wrong guesses. Requesting a new one invalidates the previous one. The server stores only a hash, bound to the address and the workspace.
- At most 5 codes are sent per address per hour, and at most 200 per workspace per hour. Requests over a limit still get `202`, and no email is sent.
- The email contains the code and the workspace's name, and nothing the person who asked for it typed, so the endpoint can't be used to send a stranger a message. It is localised in the contact's locale, or the request's `Accept-Language` for an address that isn't a contact yet (`email.support_code.*` in `locales/`).
- A wrong, used, expired or exhausted code gets `400` with `auth.code_invalid`, and the response never says which case applies.
- A member's code and a contact's code are separate: one never signs in the other way, even for the same address.
- Signing in doesn't create a contact. The contact is created the first time the person sends a request ([Their requests](#their-requests)), so an address that only signs in leaves nothing behind once its session ends.

Contact codes and sessions are kept in the workspace's database, because contacts are workspace data. Neither is written to the event log, like members' sign-ins.

## Sessions

- The session token is an opaque string starting with `mbk_`. The server stores only its SHA-256 hash.
- The cookie is `mb_contact`, with `HttpOnly`, `Secure`, `SameSite=Lax`, `Path=/v1/support` and no `Domain`, so browsers send it only to the support endpoints of the workspace host that set it.
- A session expires after 30 days without use, and after 90 days in any case. Every sign-in creates a new session and replaces any `mb_contact` cookie the request carried.
- `POST /v1/support/sign-out` ends the current session and clears the cookie (`204`). Without a session it gets `401`.
- Blocking a contact doesn't end their sessions: what they submit is dropped without telling them (`specs/mutations/blockContact.md`).
- **Cross-site requests.** A request authenticated by the `mb_contact` cookie with a method other than `GET`, `HEAD` or `OPTIONS` must carry an `Origin` header whose host equals the host the request was sent to. Otherwise it gets `403` with `problem.forbidden`.

## The signed-in contact

`GET /v1/support/me` (`getSupportMe`) needs a contact session (`401` with `problem.unauthorized` otherwise) and returns:

| Field | Notes |
|---|---|
| `email` | The address the session signed in with, in lower case. |
| `contact` | The contact with that address: `id`, `display_name` and `locale`. `null` until the person sends their first request. |

## Their requests

A signed-in contact reads and writes only their own requests. Every endpoint here needs a contact session (`401` otherwise), and a request of anyone else gets `404` with `request.not_found`, as if it didn't exist.

- `GET /v1/support/requests` (`listSupportRequests`) lists the contact's requests in every intake, newest first by `received_at` and then id, paged with `cursor` and `limit`. Before the first request it is empty.
- `GET /v1/support/requests/{requestId}` (`getSupportRequest`) returns one with its messages, oldest first.
- `POST /v1/support/requests` (`sendSupportRequest`) sends a new request through an intake, with `request_id`, `message_id`, `intake` (the intake's key), `subject`, `body_md` and optionally `display_name`, which is used only when the contact is created.
- `POST /v1/support/requests/{requestId}/messages` (`sendSupportMessage`) adds a message, with `message_id` and `body_md`.

The two writes run [`submitRequest`](mutations/submitRequest.md) and [`addContactMessage`](mutations/addContactMessage.md) with the contact as their actor, acting for themselves, and channel `form`. The contact's address is the session's, so a contact can't write as anyone else, and the address counts as verified. Both answer `202` with an empty body once the server has taken the message: it may have become a request or a message, been held, or been dropped for a blocked contact, and the answer doesn't say which (`specs/requests.md`, Held submissions). An unknown or closed intake gets `404` with `intake.not_found` or `422` with `intake.not_accepting`, and invalid fields get `400` as for the mutations. Sending the same ids again changes nothing.

The contact is created with the first request they send: an actor of kind `contact` with the session's address, the given `display_name` (or the part of the address before the `@`) and the request's `Accept-Language` as `locale`.

A contact sees less of a request than the team:

| Field | Notes |
|---|---|
| `id`, `number`, `subject`, `received_at`, `last_message_at` | As for the team. |
| `intake` | The intake's `key` and `name`. |
| `state` | `open`, `waiting` (for the contact) or `closed`. A request the team hasn't looked at yet (`new`) is shown as `open`. |

Each message has `id`, `direction`, `body_md`, `created_at` and `author_name`: the contact's own name on their messages, and on the team's replies the name the intake's `reply_name` asks for, which is the workspace's name, or the name of whoever replied. The contact never sees notes, linked items, the assignee, who else handles the intake, or anything held.
