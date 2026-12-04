# setFavorites (version 1)

Replace the caller's favourites.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `SetFavoritesArgs` in `specs/openapi/v1.yaml`. Favourites are described in [`../favorites.md`](../favorites.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `favorites` | Favorite[] | yes | The whole list in order, at most 50, without repeats. Each is `{"kind": "project" \| "team" \| "view" \| "cycle" \| "release", "id": …}`. An empty list removes every favourite. |

## Permissions

No scope is needed. Only humans acting for themselves can use it; favourites are personal.

This mutation cannot be proposed.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `favorite.not_found` | A target does not exist or the caller cannot see it. `detail` is its pointer, such as `/favorites/2`. |

A repeated favourite or an unknown kind is rejected with `mutation.args_invalid`.

## Effects

Events: `favorites.changed`, delivered only to the caller. A list equal to the stored one is applied without an event.

## Concurrency

Last writer wins: the list replaces the stored one.

## Optimistic client effect

Replace the local list.
