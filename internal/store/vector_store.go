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

	// Embed calls the embedding API to get embeddings for the given texts.
	Embed(texts []string) ([][]float32, error)

	// Lifecycle
	Close() error
}
