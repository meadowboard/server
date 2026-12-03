package tenancy

import (
	"context"
	"errors"
	"testing"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/store/storetest"
)

func TestPools_OpensEachWorkspaceOnce(t *testing.T) {
	ctx := context.Background()
	dsn := storetest.NewDatabase(t)
	opens := 0
	p := &Pools{
		ResolveDSN: func(context.Context, string) (string, error) { return dsn, nil },
		Open: func(ctx context.Context, dsn string) (*store.DB, error) {
			opens++
			return store.Open(ctx, dsn)
		},
	}
	defer p.Close()

	a, err := p.Get(ctx, "ws-a", "env:A")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	b, err := p.Get(ctx, "ws-a", "env:A")
	if err != nil {
		t.Fatalf("second Get: %v", err)
	}
	if a != b || opens != 1 {
		t.Fatalf("same workspace gave different pools (opens = %d)", opens)
	}
	if err := a.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}
}

func TestPools_ReportsResolveErrors(t *testing.T) {
	errNoSecret := errors.New("no secret")
	p := &Pools{ResolveDSN: func(context.Context, string) (string, error) { return "", errNoSecret }}
	if _, err := p.Get(context.Background(), "ws-a", "env:A"); !errors.Is(err, errNoSecret) {
		t.Fatalf("err = %v, want %v", err, errNoSecret)
	}
}

func TestPools_RefusesAWorkspaceThatFailsItsCheck(t *testing.T) {
	ctx := context.Background()
	dsn := storetest.NewDatabase(t)
	errStale := errors.New("stale schema")
	healthy := false
	p := &Pools{
		ResolveDSN: func(context.Context, string) (string, error) { return dsn, nil },
		Check: func(context.Context, *store.DB) error {
			if healthy {
				return nil
			}
			return errStale
		},
	}
	defer p.Close()

	if _, err := p.Get(ctx, "ws-a", "env:A"); !errors.Is(err, errStale) {
		t.Fatalf("err = %v, want %v", err, errStale)
	}
	// The workspace is checked again on the next request, so fixing it
	// needs no restart.
	healthy = true
	if _, err := p.Get(ctx, "ws-a", "env:A"); err != nil {
		t.Fatalf("after the fix: %v", err)
	}
}
