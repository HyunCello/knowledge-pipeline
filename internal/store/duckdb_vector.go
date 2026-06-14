package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/hyuncello/kg/internal/model"

	_ "github.com/marcboeker/go-duckdb"
)

// DuckDBVectorStore implements VectorStore using DuckDB + vLLM embedding API.
type DuckDBVectorStore struct {
	db         *sql.DB
	apiBase    string
	model      string
	apiKey     string
	dimension  int
	httpClient *http.Client
}

// NewDuckDBVectorStore creates a new VectorStore.
func NewDuckDBVectorStore(dbPath, apiBase, model, apiKey string, dimension int) (*DuckDBVectorStore, error) {
	db, err := sql.Open("duckdb", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open duckdb %s: %w", dbPath, err)
	}
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping duckdb: %w", err)
	}
	return &DuckDBVectorStore{
		db:        db,
		apiBase:   apiBase,
		model:     model,
		apiKey:    apiKey,
		dimension: dimension,
		httpClient: &http.Client{Timeout: 60 * time.Second},
	}, nil
}

// Embed calls the OpenAI-compatible /v1/embeddings endpoint.
func (s *DuckDBVectorStore) Embed(texts []string) ([][]float32, error) {
	if s.apiBase == "" {
		return nil, fmt.Errorf("embedding API base URL not configured")
	}

	reqBody := map[string]any{
		"input": texts,
		"model": s.model,
	}
	jsonBody, _ := json.Marshal(reqBody)

	url := s.apiBase + "/embeddings"
	req, err := http.NewRequest("POST", url, bytes.NewReader(jsonBody))
	if err != nil {
		return nil, fmt.Errorf("create embed request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "hyuncello-kg/0.1.0")
	if s.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+s.apiKey)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("embed API call: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read embed response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("embed API error %d: %s", resp.StatusCode, string(body))
	}

	var embedResp struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
			Index     int       `json:"index"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &embedResp); err != nil {
		return nil, fmt.Errorf("parse embed response: %w", err)
	}

	result := make([][]float32, len(texts))
	for _, d := range embedResp.Data {
		if d.Index < len(result) {
			result[d.Index] = d.Embedding
		}
	}
	return result, nil
}

// SearchByEmbedding performs vector similarity search using a pre-computed embedding.
func (s *DuckDBVectorStore) SearchByEmbedding(embedding []float32, topK int) ([]model.SearchResult, error) {
	// Build array literal: [0.1, 0.2, ...]
	arrJSON, _ := json.Marshal(embedding)

	query := fmt.Sprintf(`
		SELECT chunk_id, source_node_id, source, source_uri, content,
			created_at, doc_id, chunk_index,
			array_cosine_similarity(embedding, $1::FLOAT[%d]) as score
		FROM vdb
		ORDER BY score DESC
		LIMIT $2
	`, s.dimension)

	rows, err := s.db.Query(query, string(arrJSON), topK)
	if err != nil {
		return nil, fmt.Errorf("vector search: %w", err)
	}
	defer rows.Close()

	var results []model.SearchResult
	for rows.Next() {
		var r model.SearchResult
		var chunkID, sourceNodeID, source, sourceURI, content, docID string
		var createdAt int64
		var chunkIndex int
		var contentNull sql.NullString
		var score float64
		err := rows.Scan(&chunkID, &sourceNodeID, &source, &sourceURI, &contentNull,
			&createdAt, &docID, &chunkIndex, &score)
		if err != nil {
			return nil, fmt.Errorf("scan vector result: %w", err)
		}
		if contentNull.Valid {
			content = contentNull.String
		}
		r.DocID = docID
		if r.DocID == "" {
			r.DocID = chunkID
		}
		r.Content = content
		r.Source = "vector"
		r.Score = score
		r.Metadata = map[string]any{
			"chunk_id":        chunkID,
			"source_node_id":  sourceNodeID,
			"source_uri":      sourceURI,
			"doc_id":          docID,
			"chunk_index":     chunkIndex,
			"created_at":      createdAt,
		}
		results = append(results, r)
	}
	return results, nil
}

// Search embeds the query and performs vector similarity search.
func (s *DuckDBVectorStore) Search(query string, topK int) ([]model.SearchResult, error) {
	embeddings, err := s.Embed([]string{query})
	if err != nil {
		return nil, fmt.Errorf("embed query: %w", err)
	}
	if len(embeddings) == 0 || len(embeddings[0]) == 0 {
		return nil, fmt.Errorf("empty embedding returned")
	}
	return s.SearchByEmbedding(embeddings[0], topK)
}

// Upsert inserts or updates a chunk in the vector store.
func (s *DuckDBVectorStore) Upsert(chunk *model.Chunk) error {
	arrJSON, _ := json.Marshal(chunk.Embedding)
	query := fmt.Sprintf(`INSERT INTO vdb (chunk_id, source_node_id, source, source_uri, content, embedding, created_at, doc_id, chunk_index)
		VALUES ($1, $2, $3, $4, $5, $6::FLOAT[%d], $7, $8, $9)
		ON CONFLICT (chunk_id) DO UPDATE SET
			source_node_id=excluded.source_node_id,
			source=excluded.source,
			source_uri=excluded.source_uri,
			content=excluded.content,
			embedding=excluded.embedding,
			created_at=excluded.created_at,
			doc_id=excluded.doc_id,
			chunk_index=excluded.chunk_index`, s.dimension)
	_, err := s.db.Exec(query,
		chunk.ChunkID, chunk.SourceNodeID, chunk.Source, chunk.SourceURI, chunk.Content,
		string(arrJSON), chunk.CreatedAt, chunk.DocID, chunk.ChunkIndex)
	return err
}

// GetChunk retrieves a chunk by its chunk_id.
func (s *DuckDBVectorStore) GetChunk(chunkID string) (*model.Chunk, error) {
	query := `SELECT chunk_id, source_node_id, source, source_uri, content,
		created_at, doc_id, chunk_index
		FROM vdb WHERE chunk_id = $1`
	row := s.db.QueryRow(query, chunkID)

	var c model.Chunk
	var contentNull sql.NullString
	err := row.Scan(&c.ChunkID, &c.SourceNodeID, &c.Source, &c.SourceURI, &contentNull,
		&c.CreatedAt, &c.DocID, &c.ChunkIndex)
	if err != nil {
		return nil, fmt.Errorf("get chunk %s: %w", chunkID, err)
	}
	if contentNull.Valid {
		c.Content = contentNull.String
	}
	return &c, nil
}

// Close closes the DuckDB connection.
func (s *DuckDBVectorStore) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}
