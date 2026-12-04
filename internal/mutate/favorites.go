package mutate

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/meadowboard/server/internal/store"
)

var favoriteKinds = []string{"project", "team", "view", "cycle", "release"}

type favoriteJSON struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type setFavoritesArgs struct {
	Favorites []favoriteJSON `json:"favorites"`
}

// setFavorites implements specs/mutations/setFavorites.md.
func setFavorites(ctx context.Context, m *Mutation) error {
	var a setFavoritesArgs
	if err := m.DecodeArgs(&a); err != nil || a.Favorites == nil || len(a.Favorites) > 50 {
		return InvalidArg("/favorites")
	}
	list := make([]store.Favorite, 0, len(a.Favorites))
	for i, f := range a.Favorites {
		fav := store.Favorite{Kind: f.Kind, ID: strings.ToLower(f.ID)}
		if !slices.Contains(favoriteKinds, f.Kind) || slices.Contains(list, fav) {
			return InvalidArg(fmt.Sprintf("/favorites/%d", i))
		}
		visible, err := m.Tx.FavoriteVisible(ctx, m.Caller.Viewer, fav)
		if err != nil {
			return err
		}
		if !visible {
			return &Rejection{HTTPStatus: 422, ReasonKey: "favorite.not_found", Detail: fmt.Sprintf("/favorites/%d", i)}
		}
		list = append(list, fav)
	}
	changed, err := m.Tx.ReplaceFavorites(ctx, m.Caller.Actor.ID, list, m.Now)
	if err != nil || !changed {
		return err
	}
	out := make([]favoriteJSON, len(list))
	for i, f := range list {
		out[i] = favoriteJSON(f)
	}
	return m.EmitToPerson(ctx, "favorites.changed", store.Subject{Kind: "actor", ID: m.Caller.Actor.ID}, m.Caller.Actor.ID,
		struct {
			Favorites []favoriteJSON `json:"favorites"`
		}{out})
}
