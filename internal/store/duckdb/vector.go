package duckdb

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/hyuncello/kg/internal/model"

	_ "github.com/marcboeker/go-duckdb"
)

// VectorStore implements VectorStore using DuckDB + vLLM embedding API.
type VectorStore struct {
	db         *sql.DB
	apiBase    string
	model      string
	apiKey     string
	dimension  int
	httpClient *http.Client
}

// NewVectorStore creates a new VectorStore with its own DB connection.
// Deprecated: prefer NewVectorStoreFromDB to share a single DuckDB connection.
func NewVectorStore(dbPath, apiBase, model, apiKey string, dimension int) (*VectorStore, error) {
	db, err := sql.Open("duckdb", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open duckdb %s: %w", dbPath, err)
	}
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping duckdb: %w", err)
	}
	return &VectorStore{
		db:        db,
		apiBase:   apiBase,
		model:     model,
		apiKey:    apiKey,
		dimension: dimension,
		httpClient: &http.Client{Timeout: 60 * time.Second},
	}, nil
}

// NewVectorStoreFromDB creates a VectorStore sharing an existing *sql.DB.
// This is the preferred constructor — DuckDB does not support multiple write
// connections to the same file safely. Share the GraphStore's *sql.DB.
func NewVectorStoreFromDB(db *sql.DB, apiBase, model, apiKey string, dimension int) (*VectorStore, error) {
	if db == nil {
		return nil, fmt.Errorf("NewVectorStoreFromDB: nil db")
	}
	return &VectorStore{
		db:        db,
		apiBase:   apiBase,
		model:     model,
		apiKey:    apiKey,
		dimension: dimension,
		httpClient: &http.Client{Timeout: 60 * time.Second},
	}, nil
}

// embedPrefixes for asymmetric embedding models (bge-m3 / KURE-v1).
const (
	passagePrefix = "passage: "
	queryPrefix   = "query: "
)

// Embed calls the OpenAI-compatible /v1/embeddings endpoint for document texts.
// Applies a "passage: " prefix for asymmetric embedding models.
func (s *VectorStore) Embed(texts []string) ([][]float32, error) {
	prefixed := make([]string, len(texts))
	for i, t := range texts {
		prefixed[i] = passagePrefix + t
	}
	return s.embedRaw(prefixed)
}

// EmbedQuery calls the embedding API for a search query.
// Applies a "query: " prefix for asymmetric embedding models.
func (s *VectorStore) EmbedQuery(text string) ([]float32, error) {
	embeddings, err := s.embedRaw([]string{queryPrefix + text})
	if err != nil {
		return nil, err
	}
	if len(embeddings) == 0 || len(embeddings[0]) == 0 {
		return nil, fmt.Errorf("empty embedding returned")
	}
	return embeddings[0], nil
}

// embedRaw calls the OpenAI-compatible /v1/embeddings endpoint without prefixing.
func (s *VectorStore) embedRaw(texts []string) ([][]float32, error) {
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
func (s *VectorStore) SearchByEmbedding(embedding []float32, topK int) ([]model.SearchResult, error) {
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
func (s *VectorStore) Search(query string, topK int) ([]model.SearchResult, error) {
	embedding, err := s.EmbedQuery(query)
	if err != nil {
		return nil, fmt.Errorf("embed query: %w", err)
	}
	return s.SearchByEmbedding(embedding, topK)
}

// Upsert inserts or updates a chunk in the vector store.
func (s *VectorStore) Upsert(chunk *model.Chunk) error {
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

// contentHash computes SHA-256 hex digest of the chunk content.
func contentHash(text string) string {
	return model.ContentHash(text)
}

// HasMatchingHash checks if a chunk with the given chunk_id exists and has the same content_hash.
func (s *VectorStore) HasMatchingHash(chunkID, hash string) bool {
	var existingHash string
	err := s.db.QueryRow(`SELECT content_hash FROM vdb WHERE chunk_id = $1`, chunkID).Scan(&existingHash)
	if err != nil {
		return false // not found or error → needs embedding
	}
	return existingHash == hash
}

// UpsertWithHash upserts a chunk with content hash-based incremental indexing.
// If the chunk_id already exists with the same content_hash, the embedding is skipped
// (only metadata is updated). Returns true if the chunk was newly embedded.
func (s *VectorStore) UpsertWithHash(chunk *model.Chunk) (bool, error) {
	hash := contentHash(chunk.Content)
	chunk.ContentHash = hash

	// Check if chunk exists with same content_hash
	var existingHash string
	err := s.db.QueryRow(`SELECT content_hash FROM vdb WHERE chunk_id = $1`, chunk.ChunkID).Scan(&existingHash)
	if err == nil && existingHash == hash {
		// Content unchanged — skip embedding, just update metadata + seen_token
		_, err := s.db.Exec(`UPDATE vdb SET
			source_node_id = $1, source = $2, source_uri = $3, content_hash = $4
			WHERE chunk_id = $5`,
			chunk.SourceNodeID, chunk.Source, chunk.SourceURI, hash, chunk.ChunkID)
		return false, err
	}
	// err != nil (sql.ErrNoRows) or hash changed → need to embed

	// If chunk has no embedding yet (new chunk), the caller must embed it first.
	if len(chunk.Embedding) == 0 {
		// Embed the chunk content
		embeddings, err := s.Embed([]string{chunk.Content})
		if err != nil {
			return false, fmt.Errorf("embed chunk %s: %w", chunk.ChunkID, err)
		}
		if len(embeddings) > 0 && len(embeddings[0]) > 0 {
			chunk.Embedding = embeddings[0]
		}
	}

	arrJSON, _ := json.Marshal(chunk.Embedding)
	query := fmt.Sprintf(`INSERT INTO vdb (chunk_id, source_node_id, source, source_uri, content, embedding, created_at, doc_id, chunk_index, content_hash)
		VALUES ($1, $2, $3, $4, $5, $6::FLOAT[%d], $7, $8, $9, $10)
		ON CONFLICT (chunk_id) DO UPDATE SET
			source_node_id=excluded.source_node_id,
			source=excluded.source,
			source_uri=excluded.source_uri,
			content=excluded.content,
			embedding=excluded.embedding,
			created_at=excluded.created_at,
			doc_id=excluded.doc_id,
			chunk_index=excluded.chunk_index,
			content_hash=excluded.content_hash`, s.dimension)
	_, err = s.db.Exec(query,
		chunk.ChunkID, chunk.SourceNodeID, chunk.Source, chunk.SourceURI, chunk.Content,
		string(arrJSON), chunk.CreatedAt, chunk.DocID, chunk.ChunkIndex, hash)
	return true, err
}

// MarkSeen sets the seen_token on the given chunk IDs.
func (s *VectorStore) MarkSeen(chunkIDs []string, token string) error {
	if len(chunkIDs) == 0 {
		return nil
	}
	// Build parameterized IN clause
	placeholders := make([]string, len(chunkIDs))
	args := make([]any, 0, len(chunkIDs)+1)
	args = append(args, token)
	for i, id := range chunkIDs {
		placeholders[i] = fmt.Sprintf("$%d", i+2)
		args = append(args, id)
	}
	query := fmt.Sprintf(`UPDATE vdb SET seen_token = $1 WHERE chunk_id IN (%s)`,
		strings.Join(placeholders, ","))
	_, err := s.db.Exec(query, args...)
	return err
}

// SweepUnseen deletes chunks where seen_token != token for the given source.
// Returns the number of deleted chunks.
func (s *VectorStore) SweepUnseen(source, token string) (int, error) {
	result, err := s.db.Exec(`DELETE FROM vdb WHERE source = $1 AND seen_token != $2`, source, token)
	if err != nil {
		return 0, fmt.Errorf("sweep unseen for source %s: %w", source, err)
	}
	rows, _ := result.RowsAffected()
	return int(rows), nil
}

// GetChunk retrieves a chunk by its chunk_id.
func (s *VectorStore) GetChunk(chunkID string) (*model.Chunk, error) {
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
func (s *VectorStore) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

// SetChunkStatus updates the status column of a chunk in the vdb table.
// Used by the 3-tier pipeline: pending → queued/skipped → processed.
func (s *VectorStore) SetChunkStatus(chunkID, status string) error {
	_, err := s.db.Exec(`UPDATE vdb SET status = $1 WHERE chunk_id = $2`, status, chunkID)
	return err
}

// GetChunksByStatus returns chunk IDs with the given status, up to limit.
func (s *VectorStore) GetChunksByStatus(status string, limit int) ([]string, error) {
	rows, err := s.db.Query(`SELECT chunk_id FROM vdb WHERE status = $1 LIMIT $2`, status, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// GetChunkContent returns the content text of a chunk by its ID.
func (s *VectorStore) GetChunkContent(chunkID string) (string, error) {
	var content string
	err := s.db.QueryRow(`SELECT content FROM vdb WHERE chunk_id = $1`, chunkID).Scan(&content)
	if err != nil {
		return "", err
	}
	return content, nil
}
