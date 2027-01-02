# App manifest (draft)

Status: draft for maintainer review. The schema is `AppManifest` in `specs/openapi/v1.yaml` (JSON Schema 2020-12), with `AppUiSlot`, `AppUiNode` and `OAuthScope`.
The iframe protocol is in `specs/app-bridge.md`.

```json
{
  "manifest_version": 1,
  "id": "com.example.owncloud-attach",
  "name_key": "app.name",
  "publisher": { "name": "Example GmbH", "url": "https://example.com", "contact": "apps@example.com" },
  "version": "1.2.0",
  "license": "Apache-2.0",
  "base_url": "https://owncloud-attach.example.com",
  "locales": ["en", "cs", "de"],
  "scopes": ["items:read", "attachments:write"],
  "events": ["item.created", "item.updated"],
  "webhook": { "url": "/hooks/meadowboard" },
  "redirect_uris": ["/oauth/callback"],
  "mcp_tool_prefix": "files",
  "mcp_tools": [
    { "name": "search_files", "description_key": "tools.search.desc", "input_schema": { "type": "object" }, "endpoint": "/mcp/search_files" }
  ],
  "ui": {
    "item_side_panel": { "mode": "declarative", "endpoint": "/ui/panel" },
    "item_actions": [ { "id": "attach", "label_key": "actions.attach", "mode": "iframe", "url": "/ui/picker", "size": "large" } ],
    "settings_page": { "mode": "iframe", "url": "/ui/settings" },
    "attachment_source": { "label_key": "source.label", "picker_url": "/ui/picker", "allow_same_origin": true }
  },
  "custom_fields": [
    { "key": "storage_path", "type": "string", "label_key": "fields.path" }
  ]
}
```

## Rules

- **Scopes** are least-privilege and shown to the admin at install time. Initial scopes: `items:read`, `items:write`, `items:propose`, `config:propose`, `comments:read`, `comments:write`, `attachments:write`, `projects:read`, `projects:write`, `members:read`, `requests:read`, `requests:submit`, `requests:write`, `requests:reply` (see `specs/requests.md`), `confidential:read` (needs an explicit admin grant).
- **Declarative UI** endpoints return a JSON tree from the Meadowboard component set (card, field, text, list, button, link, badge, divider). The host renders it, validates it against the schema, and drops anything unknown.
- **Iframe UI** runs with `sandbox="allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox"` and talks only through the postMessage bridge (`@meadowboard/app-bridge`), specified in `specs/app-bridge.md`.
- **Slots for clients:** the App resource carries the installed manifest's slots as `ui` (`AppUi`) and its `locales`. Iframe slots and the attachment picker come with their URLs resolved against `base_url`; declarative slots come without one, because only the server calls their `endpoint`. Action and attachment source labels are resolved like the app's name.
- **Attachment source:** the picker returns `{ url, name, mime_type, preview_url? }`. The core stores the link only.
- **MCP tools** are proxied by the core MCP server under `<mcp_tool_prefix>__<name>`, for example `files__search_files`. Model APIs accept only letters, digits, `_` and `-` in tool names and limit their length, so the reverse-DNS app id can't be part of the name. The prefix is 2–16 lower-case letters or digits starting with a letter, and a tool name is at most 45 characters, so a full name stays within 64 characters. A manifest with `mcp_tools` must declare `mcp_tool_prefix`. The prefix is unique among the apps installed in a workspace: installing an app whose prefix another installed app already uses is refused, and an app update may not change its prefix. Calls are attributed to the agent, then the app.
- **Custom fields** are namespaced by the app's manifest `id`. Values appear on `Item.custom_fields` by manifest id and key and are changed with [`setCustomFieldValue`](mutations/setCustomFieldValue.md). An app may change only its own fields. Uninstalling an app keeps the values read-only. A manifest update that removes a field or changes its type keeps old values readable, and they can only be cleared.
- **Localisation:** every user-visible key resolves through the app's own catalogue, served at `base_url/locales/<locale>.json`: a JSON object of message keys to messages, at most 256 KiB. The server fetches the catalogue of every locale in `locales` whenever it installs the app or applies or re-checks its manifest, and keeps the last good catalogue of a locale that fails to fetch or isn't such an object. The App resource resolves the app's `name` and its custom field and option `label`s for the request's `Accept-Language` among the app's locales, then `en`, then falls back to the manifest id, field key or option value.
- Manifests are versioned. A newer `manifest_version` that the host doesn't know is rejected with a clear error.
- **Iframe sandbox:** `allow-same-origin` is added only for a slot, or an attachment source, whose manifest sets `allow_same_origin: true`, and the admin sees it as an extra permission at install time. An app needs it to keep a person signed in to the app itself, for example in a file picker.
- **MCP tool calls** are forwarded to the tool's `endpoint` as described in [MCP tool calls](#mcp-tool-calls).
- **Declarative UI** trees (`AppUiNode`) are at most 8 levels deep and 200 nodes. The server calls the slot's `endpoint` for clients, as described in [Declarative UI](#declarative-ui). A button posts `{ "action": "<id>", "context": { … } }` there and gets a new tree back.
- **Validation:** the manifest is fetched over `https` at install and on every app update, and validated against `AppManifest` (see `specs/apps.md` for installing, updating and uninstalling), which enforces these rules: `locales` must include `en`; a custom field has `options` exactly when its type is `enum`; a manifest with `events` must declare a `webhook`; a declarative UI slot has an `endpoint` and no iframe settings, and an iframe slot has a `url` and no `endpoint`.
- **Acting for people:** an app that acts on a person's behalf, with that person's visibility, declares `redirect_uris` and uses the authorization code flow (`specs/auth.md`). Each entry resolves against `base_url` and must be an `https` URL on the `base_url` host, without user info or a fragment. Tokens from the flow carry at most the app's granted scopes.
- **Presentation:** `name_key` and the optional `description_key` name the app and say what it does, in the install dialog and the app list. The optional `icon_url` is a square image shown next to the name.

## MCP tool calls

The core MCP server lists app tools with `GET /v1/app-tools` and calls them with `POST /v1/app-tools/{name}`, as any client of the public API can. A caller may call an app's tools only when it has every scope the app was granted (a person signed in with a session has every scope), so calling an app can't do more than the caller could do itself. Other tools are left out of the list, and calling them is `app_tool.not_found`. Apps can't call app tools.

When an agent calls an app tool through the core MCP server (`specs/mcp.md`):

1. The server validates the arguments against the tool's `input_schema`. Invalid arguments never reach the app: the tool result has `isError: true` and reason `app_tool.args_invalid`.
2. The server `POST`s this JSON body to the tool's `endpoint`, signed like a webhook (`specs/webhooks.md`) with the app's signing secret. It carries `webhook-id` (the `call_id`), `webhook-timestamp` and `webhook-signature`, and no `meadowboard-event-*` headers. During a secret's grace period it carries two signatures, as deliveries do.

   ```json
   {
     "call_id": "0193a5e0-…",
     "tool": "search_files",
     "arguments": { "query": "invoice" },
     "actor_id": "0193a5e0-…",
     "on_behalf_of_actor_id": "0193a5e0-…"
   }
   ```

   `call_id` is a new UUIDv7 for every call. `tool` is the name from the manifest, without the prefix. `actor_id` is the calling agent and `on_behalf_of_actor_id` its principal, so the app can decide what to return for them. The agent's access token is never forwarded. A tool with `act_for_caller` also gets an `access_token` of its own ([Acting for the caller](#acting-for-the-caller)).
3. The app answers `200` with an MCP tool result: `content` (an array of `text` and `resource_link` blocks), optionally `structuredContent` (an object) and `isError`. The server drops other content block types and passes the rest to the agent unchanged, as untrusted content.

The server waits at most 30 seconds and reads at most 1 MiB of the response. A call that times out, can't connect, answers anything but `200`, or answers with an invalid or larger body becomes a tool result with `isError: true` and reason `app_tool.failed`. The API answers these cases with the problems `app_tool.args_invalid` (422) and `app_tool.failed` (502), and the MCP server turns them into those tool results. The server does not retry, because tool calls need not be idempotent. Endpoints are checked against private and loopback addresses exactly like webhook targets.

An error result the server makes itself has one `text` block with an English sentence followed by the `reason_key`, as for mutation tools in `specs/mcp.md`, and no `structuredContent`.

A tool call changes nothing in Meadowboard by itself and records no event. A change the app makes while handling it is the app's own mutation through the public API, made with the app's token or the call's and audited with the app as its actor.

### Acting for the caller

An app's own token sees and changes what the app may, which is not what the caller may: the caller could name an item it can't see, and an agent whose changes need review could have the app make them directly. A tool that reads or changes workspace data for its caller therefore sets `act_for_caller: true`, and every call of it carries an `access_token` (it starts with `mbc_`) that the app uses for that call's API requests. An app never answers from its own token's view of an item the caller named.

- **Who it acts as.** The actor is the app, `on_behalf_of` is the caller's principal, and the role is the principal's. The app sees exactly the projects and items the caller can see, within the scopes it was granted; what only the app itself was added to doesn't count.
- **Changes.** They are audited with the app as actor and the principal as `on_behalf_of`. When the caller is an agent, its autonomy level decides whether a change applies or becomes a proposal ([Autonomy](mutations/README.md#autonomy)), and a paused agent's calls change nothing (`agent.paused`).
- **How long.** It expires 30 seconds after the call, when the server stops waiting for the answer. It stops working at once when the app is uninstalled or the caller, its principal or the principal's membership is gone, and never holds a scope that was taken from the app since. The app must not store it, and there is no refresh token.
- **What for.** `GET` operations, `POST /v1/mutations`, `POST /v1/items/query` and `POST /v1/search/similar`. Anything else, and everything that goes on after the call (the sync stream and feed, and exports), is `permission.denied`.
- **Nothing is stored.** Issuing it records no event. It is encrypted with the server's secret key (`MB_SECRET_KEY`) and bound to the workspace.

For example, a file storage app whose `attach_file` tool sets `act_for_caller` submits `addAttachment` with the call's token: the attachment names the app as its source, the item must be one the caller can see, and for an agent with autonomy `propose` the result is a proposal, which the app reports in its answer.

`AppManifestPreview` returns the manifest with this setting, so a client can tell the admin before installing that agents and people can have the app act for them.

## Declarative UI

Clients never call a declarative slot's `endpoint`. They ask the server with `POST /v1/apps/{appId}/ui` (`AppUiRenderRequest`), and it calls the app for them:

- `slot` is `item_side_panel`, `item_action` or `settings_page`. `item_id` goes with the two item slots and `action_id` with `item_action`; any other combination is `problem.bad_request`.
- `action` is the `action` of the button the person pressed. It is left out to render the slot the first time.

Only a person signed in with a session may ask; agents, apps and access tokens get `permission.denied`. For the item slots, the person must be able to see the item.

The server `POST`s this body to the slot's `endpoint` (the action's own `endpoint` for `item_action`), signed like a webhook (`specs/webhooks.md`) with the app's signing secret and a new UUIDv7 as `webhook-id`, and with no `meadowboard-event-*` headers:

```json
{
  "action": null,
  "context": {
    "slot": "item_side_panel",
    "action_id": null,
    "item_id": "0193a5e0-…",
    "project_id": "0193a5e0-…",
    "actor_id": "0193a5e0-…",
    "locale": "de"
  }
}
```

`context` matches the app bridge's `AppBridgeContext` (`specs/app-bridge.md`): `actor_id` is the person, and `item_id` and `project_id` are null for `settings_page`. The app reads the item itself through the public API, within its scopes. `locale` is the best of the app's `locales` for the request's `Accept-Language`, or `en`, and the app writes the tree's text in it.

The app answers `200` with the root `AppUiNode`. The server waits at most 10 seconds, reads at most 256 KiB, follows no redirects, and checks the endpoint against private and loopback addresses exactly like webhook targets. It then cleans the tree:

- It drops unknown properties, and `children` on node types other than `card` and `list`.
- It drops a node of an unknown type, a node without the property its type needs (`text` for `text`, `label` for `field`, `button`, `link` and `badge`, `href` for `link`, `action` for `button`), and a node with a property that breaks `AppUiNode`, such as a `link` whose `href` isn't `https` or a string over its length limit.
- A tree deeper than 8 levels, with more than 200 nodes, or whose root is dropped is invalid.

The answer is `AppUiRender` with the cleaned tree. Rendering changes nothing in Meadowboard and records no event. A change the app makes in response is its own mutation through the public API, audited with the app as its actor.

| `reason_key` | Status | When |
|---|---|---|
| `problem.bad_request` | 400 | The body doesn't match `AppUiRenderRequest`, or `item_id` and `action_id` don't fit the slot. |
| `permission.denied` | 403 | The caller isn't a person signed in with a session. |
| `app.not_found` | 404 | No app with this id is installed. |
| `app.ui_not_found` | 404 | The app has no declarative UI for this slot, or no such item action. |
| `item.not_found` | 404 | The person can't see the item, or it doesn't exist. |
| `app.secret_key_missing` | 422 | The server has no secret key to open the app's signing secret with. |
| `app.ui_failed` | 502 | The app couldn't be reached in time, didn't answer `200`, or answered with something other than a valid tree. The server does not retry. |
