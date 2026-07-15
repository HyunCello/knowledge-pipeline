package store

import "github.com/hyuncello/kg/internal/model"

// VectorStore defines the interface for vector similarity search.
type VectorStore interface {
	// Search performs vector similarity search using the query text.
	// It calls the embedding API internally to get the query embedding.
	Search(query string, topK int) ([]model.SearchResult, error)

	// SearchByEmbedding performs vector similarity search with a pre-computed embedding.
	SearchByEmbedding(embedding []float32, topK int) ([]model.SearchResult, error)

	// Upsert inserts or updates a chunk in the vector store.
	Upsert(chunk *model.Chunk) error

	// Embed calls the embedding API to get embeddings for document texts.
	// Implementations should apply a "passage:" prefix for asymmetric models.
	Embed(texts []string) ([][]float32, error)

	// EmbedQuery calls the embedding API for a search query text.
	// Implementations should apply a "query:" prefix for asymmetric models.
	EmbedQuery(text string) ([]float32, error)

	// UpsertWithHash upserts a chunk with content hash-based incremental indexing.
	// If the chunk_id already exists with the same content_hash, the embedding is skipped.
	// Returns (true, nil) if the chunk was newly embedded, (false, nil) if skipped.
	UpsertWithHash(chunk *model.Chunk) (bool, error)

	// HasMatchingHash checks if a chunk with the given chunk_id exists and has the same content_hash.
	// Returns true if the chunk exists with matching hash (embedding can be skipped).
	HasMatchingHash(chunkID, hash string) bool

	// MarkSeen sets the seen_token on the given chunk IDs.
	// Used after an ingest batch to mark which chunks are still active.
	MarkSeen(chunkIDs []string, token string) error

	// SweepUnseen deletes chunks where seen_token != token (for the given source).
	// Returns the number of deleted chunks.
	SweepUnseen(source, token string) (int, error)

	// SetChunkStatus updates the status column of a chunk (pending/queued/processed/skipped).
	// Used by the 3-tier pipeline: create_chunk sets pending, evaluator sets queued/skipped,
	// batch extractor sets processed.
	SetChunkStatus(chunkID, status string) error

	// GetChunksByStatus returns chunk IDs with the given status, up to limit.
	GetChunksByStatus(status string, limit int) ([]string, error)

	// GetChunkContent returns the content text of a chunk by its ID.
	GetChunkContent(chunkID string) (string, error)

	// Lifecycle
	Close() error
}
