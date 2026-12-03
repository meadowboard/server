package tenancy

import (
	"context"
	"fmt"
	"sync"

	"github.com/meadowboard/server/internal/store"
)

// Pools keeps one open connection pool per workspace database and opens
// them on first use.
type Pools struct {
	ResolveDSN func(ctx context.Context, ref string) (string, error)
	Open       func(ctx context.Context, dsn string) (*store.DB, error)
	// Check, when set, runs on a newly opened pool. A pool that fails it
	// is closed and not kept, so the next request checks again.
	Check func(ctx context.Context, db *store.DB) error

	mu    sync.Mutex
	pools map[string]*store.DB
}

// Get returns the pool of the given workspace, opening it if needed.
func (p *Pools) Get(ctx context.Context, workspaceID, dsnRef string) (*store.DB, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if db, ok := p.pools[workspaceID]; ok {
		return db, nil
	}
	dsn, err := p.ResolveDSN(ctx, dsnRef)
	if err != nil {
		return nil, err
	}
	open := p.Open
	if open == nil {
		open = store.Open
	}
	db, err := open(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("tenancy: open workspace %s: %w", workspaceID, err)
	}
	if p.Check != nil {
		if err := p.Check(ctx, db); err != nil {
			db.Close()
			return nil, fmt.Errorf("tenancy: workspace %s: %w", workspaceID, err)
		}
	}
	if p.pools == nil {
		p.pools = map[string]*store.DB{}
	}
	p.pools[workspaceID] = db
	return db, nil
}

// Close closes every open pool.
func (p *Pools) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, db := range p.pools {
		db.Close()
		delete(p.pools, id)
	}
}
