# Installing and updating apps (draft)

Status: draft for maintainer review. What an app can declare is in `specs/app-manifest.md`. This page covers how an app gets into a workspace, changes over time and leaves it.

## Who

Only owners and admins, signed in with a session, may preview a manifest, install, update, change the scopes of, or uninstall an app. Agents and apps can't, and a human's access token is rejected with `permission.denied`. `GET /v1/apps` and `GET /v1/apps/{appId}` are open to every member.

## Previewing

`POST /v1/apps/manifest-preview` with `manifest_url` fetches and validates the manifest under the same rules as installing (steps 1 and 2 below) and returns it as `AppManifestPreview`, without storing anything. A client shows it so the admin sees the app's publisher, version and requested scopes before choosing which to grant. `installed_app_id` names the installed app with the same manifest `id`, if there is one. The same people may use it as may install, and it answers with the same `app.manifest_unreachable` and `app.manifest_invalid` problems.

## Installing

`POST /v1/apps` with `manifest_url` and `granted_scopes`:

1. The server fetches the manifest over `https` from a public address (no loopback, private or link-local ranges, checked again after every redirect), unless its host is listed in `MB_TRUSTED_APP_HOSTS` (`specs/operations.md`), with a 10-second timeout and a 256 KB limit. `manifest_url` must be on the manifest's `base_url` host.
2. It validates the manifest against `AppManifest` and the rules in `specs/app-manifest.md`.
3. `granted_scopes` must be a subset of the manifest's `scopes`. The admin may grant fewer scopes than the app asks for. `confidential:read` is granted only when it is listed explicitly.
4. It creates the app's actor (`actor.created`), its OAuth client (`specs/auth.md`), and its webhook subscription and secret when the manifest declares a webhook, and records `app.installed`. The client secret and webhook secret are returned once, in `AppInstallation`.

A manifest `id` can be installed once per workspace. Installing it again after an uninstall re-enables the same app actor, so its history stays connected.

| `reason_key` | Status | When |
|---|---|---|
| `app.manifest_unreachable` | 422 | The manifest couldn't be fetched under the rules above. |
| `app.manifest_invalid` | 422 | The manifest doesn't validate. `detail` names the first problem. |
| `app.already_installed` | 409 | An app with this manifest `id` is installed. |
| `app.scope_not_requested` | 422 | A granted scope isn't in the manifest's `scopes`. |
| `app.tool_prefix_taken` | 409 | Another installed app declares the same `mcp_tool_prefix`. |
| `app.secret_key_missing` | 422 | The server has no secret key (`MB_SECRET_KEY`, `specs/operations.md`) to store the app's signing secret with. |

## Updating

The server fetches every installed app's manifest from its `manifest_url` once a day, and when an admin calls `POST /v1/apps/{appId}/update`.

- A new `version` that asks for no scope the app doesn't have yet is applied right away: the server records `app.updated` with the version change, and slots, custom fields and tools follow the new manifest.
- A new `version` that asks for more scopes is not applied. `App.available_update` shows the version and the extra scopes until an admin applies it with `POST /v1/apps/{appId}/update` and `granted_scopes`, which records `app.updated` and `app.scopes_changed`.
- A scope the new manifest no longer asks for is removed from `granted_scopes` (`app.scopes_changed`).
- `App.custom_fields` lists the fields of the applied manifest, so clients can offer them on items. Values of fields the manifest no longer declares stay on `Item.custom_fields` and can only be cleared; values of uninstalled apps stay there read-only.
- A manifest that can't be fetched or doesn't validate leaves the installed version in place, and `App.manifest_problem` holds the `reason_key` until a later fetch succeeds.
- A new manifest that changes `mcp_tool_prefix`, or adds one that another installed app already uses, is not applied either: `App.manifest_problem` holds `app.tool_prefix_changed` or `app.tool_prefix_taken`, because agents and their configurations refer to tools by name.

## Changing scopes

`POST /v1/apps/{appId}/update` with only `granted_scopes` changes them within the current manifest's `scopes` and records `app.scopes_changed`. Removing a scope revokes every token of the app that carries it (`token.revoked`), including tokens acting for users.

## Uninstalling

`DELETE /v1/apps/{appId}`:

- records `app.uninstalled` and disables the app's actor (`actor.disabled`),
- revokes its OAuth client, tokens and grants (`token.revoked` for each token), and deletes its webhook subscription and secrets,
- removes its UI slots and MCP tools at once.

The app's past changes, comments and custom field values stay. The values are read-only while the app is uninstalled (`specs/app-manifest.md`).
