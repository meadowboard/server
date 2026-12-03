package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// EmbeddingModel names the vectors that are current: the configured
// model, and its dimensions when the configuration fixes them.
type EmbeddingModel struct {
	Model      string
	Dimensions *int
}

// current returns a predicate that is true when embedding e is of the
// model, with the model and dimensions as arguments of q.
func (m EmbeddingModel) current(e string, q *visibility) string {
	return `(` + e + `.model = ` + q.arg(m.Model) + ` AND (` + q.arg(m.Dimensions) + `::integer IS NULL OR ` + e + `.dimensions = ` + q.arg(m.Dimensions) + `::integer))`
}

// ItemText is an item to embed.
type ItemText struct {
	ID      string
	Title   string
	BodyMD  string
	Version int64
	// Hash is the content hash of the stored embedding of the current
	// model, or nil when there is none.
	Hash []byte
}

// ItemsToEmbed returns up to limit items whose embedding is missing, of
// another model, or older than the item. Items with no current embedding
// come first.
func (db *DB) ItemsToEmbed(ctx context.Context, m EmbeddingModel, limit int) ([]ItemText, error) {
	q := newVisibility(Viewer{}, limit)
	cur := m.current("e", q)
	rows, err := db.pool.Query(ctx, `SELECT i.id::text, i.title, i.body_md, i.version, CASE WHEN `+cur+` THEN e.content_hash END
		FROM items i LEFT JOIN embeddings e ON e.item_id = i.id
		WHERE e.item_id IS NULL OR NOT `+cur+` OR e.item_version < i.version
		ORDER BY (e.item_id IS NOT NULL AND `+cur+`), i.id LIMIT $1`, q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: items to embed: %w", err)
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ItemText, error) {
		var t ItemText
		return t, r.Scan(&t.ID, &t.Title, &t.BodyMD, &t.Version, &t.Hash)
	})
	if err != nil {
		return nil, fmt.Errorf("store: items to embed: %w", err)
	}
	return list, nil
}

// Embedding is a stored item embedding.
type Embedding struct {
	ItemID      string
	Model       string
	Vector      []float32 // unit length
	ContentHash []byte
	ItemVersion int64
}

// SaveEmbedding stores an item's embedding, replacing the one it had. An
// item deleted meanwhile is skipped, and an embedding is never replaced by
// one for an older item version.
func (db *DB) SaveEmbedding(ctx context.Context, e Embedding, at time.Time) error {
	_, err := db.pool.Exec(ctx, `INSERT INTO embeddings (item_id, model, dimensions, vector, content_hash, item_version, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
		ON CONFLICT (item_id) DO UPDATE SET model = excluded.model, dimensions = excluded.dimensions, vector = excluded.vector,
			content_hash = excluded.content_hash, item_version = excluded.item_version, updated_at = excluded.updated_at
		WHERE embeddings.item_version <= excluded.item_version`,
		e.ItemID, e.Model, len(e.Vector), e.Vector, e.ContentHash, e.ItemVersion, at)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		return nil // the item was deleted
	}
	if err != nil {
		return fmt.Errorf("store: save embedding: %w", err)
	}
	return nil
}

// TouchEmbedding records that an item's embedding is still current at a
// newer item version, because its title and body didn't change.
func (db *DB) TouchEmbedding(ctx context.Context, itemID string, itemVersion int64) error {
	_, err := db.pool.Exec(ctx, `UPDATE embeddings SET item_version = $2 WHERE item_id = $1 AND item_version < $2`, itemID, itemVersion)
	if err != nil {
		return fmt.Errorf("store: touch embedding: %w", err)
	}
	return nil
}

// EmbeddingProgress counts the items, the items with an embedding of the
// model, and the embeddings of other models.
type EmbeddingProgress struct {
	Items   int64
	Current int64
	Other   int64
}

// EmbeddingProgress reports how far the items are embedded with the model.
func (db *DB) EmbeddingProgress(ctx context.Context, m EmbeddingModel) (EmbeddingProgress, error) {
	q := newVisibility(Viewer{})
	cur := m.current("e", q)
	var p EmbeddingProgress
	err := db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM items),
		count(*) FILTER (WHERE `+cur+`), count(*) FILTER (WHERE NOT `+cur+`) FROM embeddings e`, q.args...).Scan(&p.Items, &p.Current, &p.Other)
	if err != nil {
		return EmbeddingProgress{}, fmt.Errorf("store: embedding progress: %w", err)
	}
	return p, nil
}

// SimilarQuery is a search for items close to a vector.
type SimilarQuery struct {
	Model         EmbeddingModel
	Vector        []float32 // unit length
	ProjectID     string
	IncludeClosed bool
	ExcludeItemID string
	MinScore      float64
	Limit         int
}

// SimilarItem is an item with its score: the cosine similarity mapped to
// 0..1.
type SimilarItem struct {
	Item  Item
	Score float64
}

// SimilarItems returns the items the viewer can see whose current
// embedding is closest to the query vector, closest first.
func (db *DB) SimilarItems(ctx context.Context, v Viewer, s SimilarQuery) ([]SimilarItem, error) {
	q := newVisibility(v, s.Vector, s.MinScore, s.Limit)
	where := []string{s.Model.current("e", q), q.item("i", "p"), `sc.score >= $2`}
	if s.ProjectID != "" {
		where = append(where, "i.project_id = "+q.arg(s.ProjectID)+"::uuid")
	}
	if !s.IncludeClosed {
		where = append(where, "EXISTS (SELECT 1 FROM statuses st WHERE st.id = i.status_id AND st.category NOT IN ('done', 'cancelled'))")
	}
	if s.ExcludeItemID != "" {
		where = append(where, "i.id <> "+q.arg(s.ExcludeItemID)+"::uuid")
	}
	rows, err := db.pool.Query(ctx, `SELECT `+itemColumns+`, sc.score
		FROM items i JOIN projects p ON p.id = i.project_id JOIN embeddings e ON e.item_id = i.id
		CROSS JOIN LATERAL (SELECT (coalesce(sum(a::float8 * b::float8), 0) + 1) / 2 AS score FROM unnest(e.vector, $1::real[]) AS t (a, b)) sc
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY sc.score DESC, i.id LIMIT $3`, q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: similar items: %w", err)
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (SimilarItem, error) {
		var it Item
		var score float64
		err := r.Scan(&it.ID, &it.ProjectID, &it.Number, &it.Title, &it.BodyMD, &it.StatusID, &it.Priority,
			&it.AssigneeActorID, &it.CycleID, &it.ParentItemID, &it.Rank, &it.Confidential, &it.EmbargoUntil,
			&it.LabelIDs, &it.CreatedBy, &it.CreatedAt, &it.UpdatedAt, &it.Version, &it.CustomFields, &score)
		return SimilarItem{Item: it, Score: min(max(score, 0), 1)}, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: similar items: %w", err)
	}
	return list, nil
}

// GetEmbedding returns an item's embedding of the model, or ErrNotFound.
func (db *DB) GetEmbedding(ctx context.Context, itemID string, m EmbeddingModel) (Embedding, error) {
	q := newVisibility(Viewer{}, itemID)
	var e Embedding
	err := db.pool.QueryRow(ctx, `SELECT e.item_id::text, e.model, e.vector, e.content_hash, e.item_version FROM embeddings e
		WHERE e.item_id = $1 AND `+m.current("e", q), q.args...).Scan(&e.ItemID, &e.Model, &e.Vector, &e.ContentHash, &e.ItemVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return Embedding{}, ErrNotFound
	}
	if err != nil {
		return Embedding{}, fmt.Errorf("store: get embedding: %w", err)
	}
	return e, nil
}
