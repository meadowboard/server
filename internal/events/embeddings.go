package events

import (
	"context"
	"crypto/sha256"
	"log/slog"
	"time"

	"github.com/meadowboard/server/internal/models"
	"github.com/meadowboard/server/internal/secrets"
	"github.com/meadowboard/server/internal/store"
)

// Embedding settings (specs/model-providers.md, Embeddings and model
// changes).
const (
	embedBatch = 32
	// embedBatchesPerRound bounds the provider requests one workspace gets
	// per round, so a large re-embed doesn't hold up the others.
	embedBatchesPerRound = 10
)

// Embedder computes the vectors of embeddings. *models.Client implements
// it.
type Embedder interface {
	Embed(ctx context.Context, p models.Provider, texts []string) ([][]float32, error)
}

// ItemEmbedder keeps every workspace's item embeddings current with its
// embedding provider: it embeds new and changed items, and every item
// again after the model changes.
type ItemEmbedder struct {
	Routes   Routes
	Pools    Pools
	Key      *secrets.Key // nil when MB_SECRET_KEY is not set
	Embedder Embedder
	Now      func() time.Time
	Log      *slog.Logger
}

// EmbeddingText is the text an item is embedded from: its title and its
// Markdown body.
func EmbeddingText(title, body string) string {
	if body == "" {
		return title
	}
	return title + "\n\n" + body
}

// contentHash identifies the text an embedding was made from, with the
// model, so a changed model never counts as unchanged text.
func contentHash(model, text string) []byte {
	sum := sha256.Sum256([]byte(model + "\x00" + text))
	return sum[:]
}

// EmbeddingProvider returns a workspace's embedding provider with its key
// opened, or ok false when it has none or its key can't be opened.
func EmbeddingProvider(ctx context.Context, db *store.DB, key *secrets.Key, workspaceID string) (models.Provider, store.EmbeddingModel, bool, error) {
	providers, err := db.ListModelProviders(ctx)
	if err != nil {
		return models.Provider{}, store.EmbeddingModel{}, false, err
	}
	sp, ok := providers[models.RoleEmbeddings]
	if !ok {
		return models.Provider{}, store.EmbeddingModel{}, false, nil
	}
	p := models.Provider{Role: sp.Role, Kind: sp.Kind, BaseURL: sp.BaseURL, Model: sp.Model, Dimensions: sp.Dimensions}
	if sp.APIKeyRef != nil {
		if key == nil {
			return models.Provider{}, store.EmbeddingModel{}, false, nil
		}
		plain, err := key.Open(*sp.APIKeyRef, models.KeyPurpose(workspaceID, sp.Role))
		if err != nil {
			return models.Provider{}, store.EmbeddingModel{}, false, nil
		}
		p.APIKey = plain
	}
	return p, store.EmbeddingModel{Model: sp.Model, Dimensions: sp.Dimensions}, true, nil
}

// Embed brings every workspace's embeddings up to date, a bounded amount
// per workspace. A workspace that fails is logged, and the others are
// still embedded.
func (e *ItemEmbedder) Embed(ctx context.Context) error {
	routes, err := e.Routes.ListMigratableWorkspaces(ctx)
	if err != nil {
		return err
	}
	for _, r := range routes {
		db, err := e.Pools.Get(ctx, r.ID, r.DSNRef)
		if err == nil {
			err = e.EmbedWorkspace(ctx, r.ID, db)
		}
		if err != nil && ctx.Err() == nil {
			e.Log.Warn("embedding items failed", "workspace", r.Slug, "error", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// Run embeds now and then once per interval, until ctx ends.
func (e *ItemEmbedder) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := e.Embed(ctx); err != nil && ctx.Err() == nil {
			e.Log.Error("embedding items failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// EmbedWorkspace embeds what is due in one workspace, at most
// embedBatchesPerRound requests.
func (e *ItemEmbedder) EmbedWorkspace(ctx context.Context, workspaceID string, db *store.DB) error {
	p, model, ok, err := EmbeddingProvider(ctx, db, e.Key, workspaceID)
	if err != nil || !ok {
		return err
	}
	for range embedBatchesPerRound {
		items, err := db.ItemsToEmbed(ctx, model, embedBatch)
		if err != nil || len(items) == 0 {
			return err
		}
		var texts []string
		var todo []store.ItemText
		var hashes [][]byte
		for _, it := range items {
			text := EmbeddingText(it.Title, it.BodyMD)
			hash := contentHash(p.Model, text)
			if it.Hash != nil && string(it.Hash) == string(hash) {
				// Only something other than the title and body changed.
				if err := db.TouchEmbedding(ctx, it.ID, it.Version); err != nil {
					return err
				}
				continue
			}
			texts, todo, hashes = append(texts, text), append(todo, it), append(hashes, hash)
		}
		if len(texts) == 0 {
			continue
		}
		vectors, err := e.Embedder.Embed(ctx, p, texts)
		if err != nil {
			return err
		}
		now := e.Now()
		for i, it := range todo {
			if !models.Normalize(vectors[i]) {
				vectors[i] = make([]float32, len(vectors[i])) // a zero vector matches nothing
			}
			if err := db.SaveEmbedding(ctx, store.Embedding{ItemID: it.ID, Model: p.Model, Vector: vectors[i], ContentHash: hashes[i],
				ItemVersion: it.Version}, now); err != nil {
				return err
			}
		}
	}
	return nil
}
