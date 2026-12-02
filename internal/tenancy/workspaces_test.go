package tenancy

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

type fakeRoutes struct {
	routes []store.WorkspaceRoute
	err    error
}

func (f fakeRoutes) ListMigratableWorkspaces(context.Context) ([]store.WorkspaceRoute, error) {
	return f.routes, f.err
}

func TestControlPlaneWorkspaces_ResolvesEachDSNRef(t *testing.T) {
	lister := ControlPlaneWorkspaces{
		Routes: fakeRoutes{routes: []store.WorkspaceRoute{
			{ID: "id-a", Slug: "a", DSNRef: "ref:a"},
			{ID: "id-b", Slug: "b", DSNRef: "ref:b"},
		}},
		ResolveDSN: func(_ context.Context, ref string) (string, error) { return "dsn-for-" + ref, nil },
	}

	got, err := lister.ListWorkspaces(context.Background())
	if err != nil {
		t.Fatalf("ListWorkspaces: %v", err)
	}
	want := []Workspace{{ID: "id-a", DSN: "dsn-for-ref:a"}, {ID: "id-b", DSN: "dsn-for-ref:b"}}
	if !slices.Equal(got, want) {
		t.Fatalf("workspaces = %+v, want %+v", got, want)
	}
}

func TestControlPlaneWorkspaces_MarksAWorkspaceWhoseDSNCannotBeResolved(t *testing.T) {
	errNoSecret := errors.New("no such secret")
	lister := ControlPlaneWorkspaces{
		Routes: fakeRoutes{routes: []store.WorkspaceRoute{
			{ID: "id-a", Slug: "a", DSNRef: "ref:a"},
			{ID: "id-b", Slug: "b", DSNRef: "ref:b"},
		}},
		ResolveDSN: func(_ context.Context, ref string) (string, error) {
			if ref == "ref:a" {
				return "", errNoSecret
			}
			return "dsn-b", nil
		},
	}

	got, err := lister.ListWorkspaces(context.Background())
	if err != nil {
		t.Fatalf("ListWorkspaces: %v", err)
	}
	if len(got) != 2 || !errors.Is(got[0].Err, errNoSecret) || got[1].Err != nil || got[1].DSN != "dsn-b" {
		t.Fatalf("workspaces = %+v, want a marked with the resolve error and b resolved", got)
	}
}

func TestControlPlaneWorkspaces_PassesOnListErrors(t *testing.T) {
	errDown := errors.New("database down")
	lister := ControlPlaneWorkspaces{Routes: fakeRoutes{err: errDown}}

	if _, err := lister.ListWorkspaces(context.Background()); !errors.Is(err, errDown) {
		t.Fatalf("err = %v, want %v", err, errDown)
	}
}
