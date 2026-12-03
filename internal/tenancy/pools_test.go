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
