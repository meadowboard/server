# Preferences

Status: draft for maintainer review.

Preferences are how a person likes the client to look and read: theme, contrast, density and language. The server stores them per person, so they follow the person to every device and client, and sync clients keep them offline like the rest of the workspace.

## What is stored

| Key | Values | Means |
|---|---|---|
| `theme` | `system`, `light`, `dark` | Colour scheme. |
| `contrast` | `system`, `standard`, `more` | `more` uses the high-contrast themes. |
| `density` | `system`, `compact`, `comfortable` | Row and control size. |
| `language` | `system` or a BCP 47 language tag, such as `cs` or `de-AT` | The interface language. A client that doesn't support the tag picks its closest match. |

`system` means "follow the operating system or browser" and is the default for every key. Preferences are stored per person in each workspace, next to their favourites and notification settings. Agents and apps have none.

## Reading and changing

`GET /v1/preferences` returns every key, with `system` for those never set. The `setPreferences` mutation changes the keys it is given and leaves the others alone; setting a key to `system` resets it. Each change emits `preferences.changed` with the whole object after it, delivered only to the person, and sync snapshots carry the object as `preferences`.

## This device only

A client may let a person override a preference on one device, for example a comfortable density on a tablet. Such overrides stay on the device and are never sent to the server; the client applies them on top of the synced preferences and should show that they are local.
