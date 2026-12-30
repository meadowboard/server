# App bridge (draft)

Status: draft for maintainer review. The protocol between the Meadowboard client (the host) and an app's UI running in a sandboxed iframe (see the `iframe` mode of `AppUiSlot` in `specs/app-manifest.md`). `@meadowboard/app-bridge` implements both sides. The message schemas are `AppBridgeMessage` and the `AppBridge*` schemas it refers to in `specs/openapi/v1.yaml`.

The bridge gives an app nothing the user and the app could not do through the public API: every request is checked against the app's granted scopes, made with the signed-in user's permissions, and re-checked by the server.

## Loading the iframe

The host loads the slot's `url` (resolved against the manifest's `base_url`) with these query parameters added, so the app can render its first frame in the right language and colours before the handshake:

| Parameter | Value |
|---|---|
| `mb_locale` | The user's locale as a BCP 47 tag, chosen from the manifest's `locales` (falling back to `en`) |
| `mb_theme` | `light`, `dark`, `high-contrast-light` or `high-contrast-dark` |

They are hints only. The values in `connect` are authoritative. The URL never carries ids, tokens or other user data.

The iframe has `sandbox="allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox"` (plus `allow-same-origin` only when the manifest sets `allow_same_origin` for the slot or attachment source), `referrerpolicy="no-referrer"` and a `title` from the slot's label. The host keeps it visually hidden behind a loading indicator until the app sends `ready`, and shows an error state if `ready` does not arrive within 10 seconds.

The sandbox covers the frame, not the pages it opens: a link with `target="_blank"` or a window opened on a click is an ordinary page of its own origin, as if the user had followed a link in the client. Without that, the pages would inherit the sandbox, and a sign-in or another site opened from an app would not work.

## Handshake

```
app  → window.parent   hello     { versions: [1] }
host → app (window)    connect   { version, app, locale, theme, scopes, context }  + MessagePort
app  → host (port)     ready
```

1. The app posts `hello` to `window.parent` with target origin `"*"`. It carries no data, so the open target origin leaks nothing.
2. The host accepts a `hello` only when `event.source` is the `contentWindow` of an iframe it created for an app slot, and only the first one per page load. Without `allow-same-origin` the iframe's origin is opaque (`"null"`), so `event.source` is the check that matters. With `allow-same-origin` the host also requires `event.origin` to be the origin of the slot's `url`.
3. The host creates a `MessageChannel`, keeps one port and transfers the other in `connect`, posted to `event.source` (target origin `"*"` for an opaque origin, otherwise the slot's origin). `version` is the highest version both sides list. If they share none, the host sends `connect` with `version: null` and no port, and shows the error state.
4. The app checks that `event.source` is `window.parent` and that `event.origin` is the origin of a workspace it is installed in (apps learn the workspace URL from the `app.installed` event delivered to their webhook). It ignores every other `connect`.
5. From then on, both sides talk only over the port. The app sends `ready` when it can handle messages.

A navigation inside the iframe ends the page load and its port. The new page starts again with `hello`.

## Messages

Every message is a JSON-compatible object (sent with structured clone, so no functions or DOM objects) with these common fields:

| Field | Meaning |
|---|---|
| `mb` | Always `"app-bridge"`. Lets both sides ignore unrelated `postMessage` traffic. |
| `v` | The protocol version, `1`. |
| `type` | `hello`, `connect`, `ready`, `request`, `response` or `event`. |

Unknown `type`s, unknown `method`s in events and unknown properties are ignored, so either side can add them compatibly. Messages over 256 KiB are dropped.

### Requests and responses

The app sends `request` with an `id` (a string up to 64 characters, unique among its pending requests), a `method` and `params`. The host answers with exactly one `response` with `reply_to` set to that `id` and either `result` (`ok: true`) or `error` (`ok: false`). Responses can arrive in any order.

An app may have at most 20 requests without a response. Further requests get `bridge.rate_limited` straight away.

| `method` | `params` | `result` | Needs scope |
|---|---|---|---|
| `context.get` | none | `AppBridgeContext` | none |
| `item.get` | `item_id` | `ItemDetail` (as `getItem`) | `items:read` |
| `items.list` | the query parameters of `listItems` | the `listItems` response | `items:read` |
| `project.get` | `project_id` | `ProjectDetail` (as `getProject`) | `projects:read` |
| `comments.list` | `item_id`, `cursor`, `limit` | the `listComments` response | `comments:read` |
| `mutation.submit` | `mutation` (a `Mutation`) | `MutationResult` | every scope in the mutation's `x-meadowboard-mutation.scopes` |
| `navigate` | `item_id` or `project_id` | `{}` | none |
| `notify` | `message` (plain text, already localised by the app, at most 300 characters) and `tone` (`info`, `success`, `warning`, `danger`) | `{}` | none |
| `resize` | `height` in CSS pixels | `{ height }`, the height the host applied | none |
| `dialog.close` | `result` (optional, any JSON value up to 64 KiB) | none: the iframe is removed | none |

Rules:

- **Reads** are made by the host through the public API with the user's session. An item, comment or project the user may not see is `<kind>.not_found`, exactly as over HTTP. Confidential items also need `confidential:read` in the app's granted scopes; without it they are `item.not_found` too, so the app cannot tell them apart from items that don't exist.
- **Mutations** are submitted by the host with `via_app` set to the app's actor id in the mutation envelope. The server records the app as the actor and the user as `on_behalf_of`, and applies the mutation only if both the user's permissions and the app's granted scopes allow it. Mutations that only humans may submit (`x-meadowboard-mutation.actors` is `[human]`) are refused with `permission.denied`. Before submitting a `high` risk mutation, the host asks the user to confirm in its own dialog, naming the app and the change; if the user declines, the response is `bridge.user_cancelled`. The `client_mutation_id` comes from the app, so it can retry safely.
- **`navigate`** moves the host to the item or project, if the user may see it. It never opens arbitrary URLs. Apps use ordinary links with `target="_blank"` for that.
- **`notify`** shows the message in the host's status region (a polite live region; `danger` uses an assertive one). The host shows at most one notification per app every 2 seconds and drops the rest.
- **`resize`** applies to inline slots (`item_side_panel`, `settings_page`). The host clamps the height to between 48 and 2000 pixels and ignores width; the slot's width is set by the host layout. Dialogs (`item_actions`, `attachment_source`) have fixed sizes from the slot's `size`, and the host answers `resize` there with the unchanged height.
- **`dialog.close`** applies to dialogs. For `attachment_source` pickers, `result` must be an `AppBridgeAttachmentPick` (`url`, `name`, `mime_type`, optional `preview_url`, all `https`). The host validates it and then adds the attachment with `addAttachment`, on behalf of the user. The user can also close a dialog with the host's own close button or Escape; the app then gets no further messages.

### Errors

`error` is an `AppBridgeError`: a `reason_key`, an optional English `detail` for developers, and for scope errors the missing `scope`.

| `reason_key` | When |
|---|---|
| `bridge.unknown_method` | The host does not know `method`. |
| `bridge.params_invalid` | `params` don't match the method. |
| `bridge.scope_missing` | The app's granted scopes don't include `scope`. |
| `bridge.not_available` | The method doesn't apply to this slot, such as `dialog.close` in a side panel or `item.get` without an item in context and no `item_id`. |
| `bridge.rate_limited` | Too many pending requests. |
| `bridge.user_cancelled` | The user declined a confirmation. |
| `bridge.offline` | The host is offline and the request needs the server. `mutation.submit` is not queued for apps. |
| any API `reason_key` | Passed through from the API, for example `item.not_found`, `permission.denied` or a mutation's own rejection reasons. |

### Events

The host pushes `event` messages with an `event` name and `data`. Events need no response.

| `event` | `data` | When |
|---|---|---|
| `context.changed` | `AppBridgeContext` | The side panel now shows another item, or the project changed. |
| `theme.changed` | `AppBridgeTheme` | The user switched theme. |
| `locale.changed` | `locale` | The user switched language. If the app lacks it, the host sends the fallback it chose. |
| `item.updated` | `Item` | The item in context changed (any event that changes its `version`). Sent only with `items:read`. |
| `item.removed` | `item_id` | The item in context was deleted or the user lost access. The side panel closes right after. |
| `visibility.changed` | `visible` | The slot was hidden or shown, so the app can pause work. |

## Context

`AppBridgeContext` tells the app where it is: `slot` (`item_side_panel`, `item_action`, `settings_page` or `attachment_source`), `action_id` for item actions, `workspace_url`, `project_id` and `item_id` when there is one, and the signed-in user's `actor_id`. It never includes data the app could not read with its scopes. Items come through `item.get`, which checks them.

## Theme and locale

`AppBridgeTheme` has a `name` (`light`, `dark`, `high-contrast-light` or `high-contrast-dark`, the same themes as the client) and `tokens`, a map of the host's CSS custom properties (`--mb-` followed by lowercase letters, digits and hyphens) to their current values, for example `--mb-color-bg`, `--mb-color-surface`, `--mb-color-text`, `--mb-color-text-muted`, `--mb-color-border`, `--mb-color-accent`, `--mb-color-on-accent`, `--mb-color-focus`, `--mb-color-link` and `--mb-color-danger`. High-contrast themes keep text at 7:1 or more, and an app that uses the tokens inherits that. The app sets them on its root element to match the host. Apps must render sensibly when a token is missing, because the set can grow and shrink between versions.

`locale` is a BCP 47 tag from the app's own `locales`. The app formats numbers, dates and lists with `Intl` for that locale and sets `lang` and `dir` on its root element.

## Accessibility

The bridge does not change WCAG obligations: the app's iframe content must meet WCAG 2.2 AA on its own. The host makes the frame part of a coherent page:

- The iframe has a `title`, and dialogs are host `dialog` elements with the slot's label as their accessible name. The host moves focus into the iframe when a dialog opens and returns it to the triggering control when it closes.
- Escape closes a dialog even when focus is inside the iframe, because the app library forwards an unhandled Escape key as a `request` with method `dialog.close`.
- Notifications use the host's live regions, so screen-reader users hear app messages the same way as host messages.

## Security

- The app never receives the user's session cookie or an access token. Everything it does goes through requests the host checks and the server re-checks.
- The host treats every message from an app as hostile input: it validates each message against the schemas before acting and drops anything that doesn't match.
- The host never evaluates code, HTML or URLs from an app, except attachment URLs, which must be `https` and are shown as links only.
- A port that sends malformed messages 10 times is closed and the iframe shows the error state.
