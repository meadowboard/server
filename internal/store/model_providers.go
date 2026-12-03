package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ModelProvider is the provider configured for a role
// (specs/model-providers.md).
type ModelProvider struct {
	ID         string
	Role       string
	Kind       string
	BaseURL    string
	Model      string
	Dimensions *int
	// APIKeyRef is the sealed API key, or nil when there is none.
	APIKeyRef *string
	UpdatedAt time.Time
}

const modelProviderColumns = `id::text, role, kind, base_url, model, dimensions, api_key_ref, updated_at`

func scanModelProvider(r pgx.CollectableRow) (ModelProvider, error) {
	var p ModelProvider
	return p, r.Scan(&p.ID, &p.Role, &p.Kind, &p.BaseURL, &p.Model, &p.Dimensions, &p.APIKeyRef, &p.UpdatedAt)
}

// ListModelProviders returns the configured providers by role.
func (db *DB) ListModelProviders(ctx context.Context) (map[string]ModelProvider, error) {
	rows, err := db.pool.Query(ctx, `SELECT `+modelProviderColumns+` FROM model_providers`)
	if err != nil {
		return nil, fmt.Errorf("store: list model providers: %w", err)
	}
	list, err := pgx.CollectRows(rows, scanModelProvider)
	if err != nil {
		return nil, fmt.Errorf("store: list model providers: %w", err)
	}
	out := make(map[string]ModelProvider, len(list))
	for _, p := range list {
		out[p.Role] = p
	}
	return out, nil
}

// LockModelProvider returns the provider for a role and locks it until
// the transaction ends, or returns ErrNotFound.
func (tx *Tx) LockModelProvider(ctx context.Context, role string) (ModelProvider, error) {
	rows, err := tx.tx.Query(ctx, `SELECT `+modelProviderColumns+` FROM model_providers WHERE role = $1 FOR UPDATE`, role)
	if err != nil {
		return ModelProvider{}, fmt.Errorf("store: read model provider: %w", err)
	}
	p, err := pgx.CollectExactlyOneRow(rows, scanModelProvider)
	if errors.Is(err, pgx.ErrNoRows) {
		return ModelProvider{}, ErrNotFound
	}
	if err != nil {
		return ModelProvider{}, fmt.Errorf("store: read model provider: %w", err)
	}
	return p, nil
}

// SaveModelProvider configures the provider for p.Role, replacing the one
// there. A replaced provider keeps its id.
func (tx *Tx) SaveModelProvider(ctx context.Context, p ModelProvider, actorID string, at time.Time) (ModelProvider, error) {
	rows, err := tx.tx.Query(ctx, `INSERT INTO model_providers (id, role, kind, base_url, model, dimensions, api_key_ref, created_by, created_at, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $8, $9)
		ON CONFLICT (role) DO UPDATE SET kind = excluded.kind, base_url = excluded.base_url, model = excluded.model,
			dimensions = excluded.dimensions, api_key_ref = excluded.api_key_ref, updated_by = excluded.updated_by, updated_at = excluded.updated_at
		RETURNING `+modelProviderColumns, p.ID, p.Role, p.Kind, p.BaseURL, p.Model, p.Dimensions, p.APIKeyRef, actorID, at)
	if err != nil {
		return ModelProvider{}, fmt.Errorf("store: save model provider: %w", err)
	}
	saved, err := pgx.CollectExactlyOneRow(rows, scanModelProvider)
	if err != nil {
		return ModelProvider{}, fmt.Errorf("store: save model provider: %w", err)
	}
	return saved, nil
}

// DeleteModelProvider clears the provider for a role.
func (tx *Tx) DeleteModelProvider(ctx context.Context, role string) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM model_providers WHERE role = $1`, role); err != nil {
		return fmt.Errorf("store: delete model provider: %w", err)
	}
	return nil
}
