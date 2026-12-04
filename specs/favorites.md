# Favourites

Status: draft for maintainer review.

Favourites are each person's shortcuts: projects, teams, views, cycles and releases pinned to the top of the sidebar, in the order the person chooses. They are personal, like notification preferences, and only people have them.

- `GET /v1/favorites` returns the caller's list. A favourite whose target was deleted, or that the caller can no longer see, is left out. It stays stored, and it comes back if the caller can see the target again.
- [`setFavorites`](mutations/setFavorites.md) replaces the whole list. Clients send the full list after each change (pin, unpin, reorder), so reordering is one mutation and the last writer wins.
- `favorites.changed` carries the new list and reaches only the person, so their other devices follow.

At most 50 favourites. Clients offer reordering by drag and by Move up and Move down in each favourite's menu, so it works by keyboard and with a single pointer.
