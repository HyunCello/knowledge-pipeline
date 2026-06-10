package query

import (
	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// VectorSearch performs vector similarity search.
func VectorSearch(vs store.VectorStore, query string, topK int) ([]model.SearchResult, error) {
	return vs.Search(query, topK)
}

// VectorSearchByEmbedding performs vector search with a pre-computed embedding.
func VectorSearchByEmbedding(vs store.VectorStore, embedding []float32, topK int) ([]model.SearchResult, error) {
	return vs.SearchByEmbedding(embedding, topK)
}
