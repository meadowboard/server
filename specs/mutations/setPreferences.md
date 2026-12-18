# setPreferences (version 1)

Change the caller's preferences.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `SetPreferencesArgs` in `specs/openapi/v1.yaml`. Preferences are described in [`../preferences.md`](../preferences.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `preferences` | object | yes | The keys to change, each with its new value (`theme`, `contrast`, `density`, `motion`, `sidebar`, `language`, `week_start`, `time_format`). At least one key. A key's default (`system`, or `start` for `sidebar`) resets it. |

## Permissions

No scope is needed. Only humans acting for themselves can use it; preferences are personal.

This mutation cannot be proposed.

## Validation

An unknown key or a value the key does not take is rejected with `mutation.args_invalid`, pointing at the key, such as `/preferences/theme`.

## Effects

Events: `preferences.changed`, delivered only to the caller, carrying every key after the change. A change that leaves every key as it was is applied without an event.

## Concurrency

Last writer wins for each key. Changes to different keys commute.

## Optimistic client effect

Set the given keys in the local preferences.
