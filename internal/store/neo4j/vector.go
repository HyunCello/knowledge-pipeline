package neo4j

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/hyuncello/kg/internal/model"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
)

// VectorStore implements VectorStore using Neo4j + the OpenAI-compatible
// embedding API. It shares the Neo4j driver with GraphStore.
type VectorStore struct {
	driver     neo4j.DriverWithContext
	apiBase    string
	model      string
	apiKey     string
	dimension  int
	httpClient *http.Client
}

// NewVectorStore creates a new VectorStore sharing an existing Neo4j driver.
func NewVectorStore(driver neo4j.DriverWithContext, apiBase, model, apiKey string, dimension int) (*VectorStore, error) {
	if driver == nil {
		return nil, fmt.Errorf("NewVectorStore: nil driver")
	}
	return &VectorStore{
		driver:     driver,
		apiBase:    apiBase,
		model:      model,
		apiKey:     apiKey,
		dimension:  dimension,
		httpClient: &http.Client{Timeout: 60 * time.Second},
	}, nil
}

// embedPrefixes for asymmetric embedding models (bge-m3 / KURE-v1).
const (
	neo4jPassagePrefix = "passage: "
	neo4jQueryPrefix   = "query: "
)

// Embed calls the OpenAI-compatible /v1/embeddings endpoint for document texts.
func (s *VectorStore) Embed(texts []string) ([][]float32, error) {
	prefixed := make([]string, len(texts))
	for i, t := range texts {
		prefixed[i] = neo4jPassagePrefix + t
	}
	return s.embedRaw(prefixed)
}

// EmbedQuery calls the embedding API for a search query.
func (s *VectorStore) EmbedQuery(text string) ([]float32, error) {
	embeddings, err := s.embedRaw([]string{neo4jQueryPrefix + text})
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

// float32To64 converts a []float32 embedding to []float64 for Neo4j storage.
func float32To64(v []float32) []float64 {
	out := make([]float64, len(v))
	for i, f := range v {
		out[i] = float64(f)
	}
	return out
}

// SearchByEmbedding performs vector similarity search using a pre-computed embedding.
func (s *VectorStore) SearchByEmbedding(embedding []float32, topK int) ([]model.SearchResult, error) {
	ctx := context.Background()
	emb64 := float32To64(embedding)
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`CALL db.index.vector.queryNodes('chunk_embedding', $topK, $embedding)
		 YIELD node, score
		 RETURN node.chunk_id AS chunk_id, node.source AS source, node.source_uri AS source_uri,
		        node.content AS content, node.doc_id AS doc_id, node.chunk_index AS chunk_index,
		        node.created_at AS created_at, node.source_node_id AS source_node_id, score`,
		map[string]any{"topK": topK, "embedding": emb64},
		neo4j.EagerResultTransformer,
	)
	if err != nil {
		return nil, fmt.Errorf("neo4j vector search: %w", err)
	}
	var results []model.SearchResult
	for _, rec := range result.Records {
		var r model.SearchResult
		chunkID, _, _ := neo4j.GetRecordValue[string](rec, "chunk_id")
		sourceNodeID, _, _ := neo4j.GetRecordValue[string](rec, "source_node_id")
		sourceURI, _, _ := neo4j.GetRecordValue[string](rec, "source_uri")
		content, _, _ := neo4j.GetRecordValue[string](rec, "content")
		docID, _, _ := neo4j.GetRecordValue[string](rec, "doc_id")
		chunkIndex, _, _ := neo4j.GetRecordValue[int64](rec, "chunk_index")
		createdAt, _, _ := neo4j.GetRecordValue[int64](rec, "created_at")
		score, _, _ := neo4j.GetRecordValue[float64](rec, "score")

		r.DocID = docID
		if r.DocID == "" {
			r.DocID = chunkID
		}
		r.Content = content
		r.Source = "vector"
		r.Score = score
		r.Metadata = map[string]any{
			"chunk_id":       chunkID,
			"source_node_id": sourceNodeID,
			"source_uri":     sourceURI,
			"doc_id":         docID,
			"chunk_index":    int(chunkIndex),
			"created_at":     createdAt,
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
	ctx := context.Background()
	emb64 := float32To64(chunk.Embedding)
	_, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MERGE (c:Chunk {chunk_id: $chunk_id})
		 SET c.source_node_id = $source_node_id, c.source = $source, c.source_uri = $source_uri,
		     c.content = $content, c.embedding = $embedding, c.created_at = $created_at,
		     c.doc_id = $doc_id, c.chunk_index = $chunk_index,
		     c.content_hash = $content_hash, c.seen_token = $seen_token`,
		map[string]any{
			"chunk_id":       chunk.ChunkID,
			"source_node_id": chunk.SourceNodeID,
			"source":         chunk.Source,
			"source_uri":     chunk.SourceURI,
			"content":        chunk.Content,
			"embedding":      emb64,
			"created_at":     chunk.CreatedAt,
			"doc_id":         chunk.DocID,
			"chunk_index":    chunk.ChunkIndex,
			"content_hash":   chunk.ContentHash,
			"seen_token":     chunk.SeenToken,
		},
		neo4j.EagerResultTransformer,
	)
	return err
}

// HasMatchingHash checks if a chunk with the given chunk_id exists and has the same content_hash.
func (s *VectorStore) HasMatchingHash(chunkID, hash string) bool {
	ctx := context.Background()
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (c:Chunk {chunk_id: $chunk_id}) RETURN c.content_hash AS content_hash LIMIT 1`,
		map[string]any{"chunk_id": chunkID},
		neo4j.EagerResultTransformer,
	)
	if err != nil || len(result.Records) == 0 {
		return false
	}
	existingHash, _, _ := neo4j.GetRecordValue[string](result.Records[0], "content_hash")
	return existingHash == hash
}

// UpsertWithHash upserts a chunk with content hash-based incremental indexing.
// If the chunk_id already exists with the same content_hash, the embedding is skipped.
// Returns true if the chunk was newly embedded.
func (s *VectorStore) UpsertWithHash(chunk *model.Chunk) (bool, error) {
	hash := model.ContentHash(chunk.Content)
	chunk.ContentHash = hash

	ctx := context.Background()
	// Check if chunk exists with same content_hash
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (c:Chunk {chunk_id: $chunk_id}) RETURN c.content_hash AS content_hash LIMIT 1`,
		map[string]any{"chunk_id": chunk.ChunkID},
		neo4j.EagerResultTransformer,
	)
	if err == nil && len(result.Records) > 0 {
		existingHash, _, _ := neo4j.GetRecordValue[string](result.Records[0], "content_hash")
		if existingHash == hash {
			// Content unchanged — skip embedding, just update metadata
			_, err := neo4j.ExecuteQuery(ctx, s.driver,
				`MATCH (c:Chunk {chunk_id: $chunk_id})
				 SET c.source_node_id = $source_node_id, c.source = $source,
				     c.source_uri = $source_uri, c.content_hash = $content_hash`,
				map[string]any{
					"chunk_id":       chunk.ChunkID,
					"source_node_id": chunk.SourceNodeID,
					"source":         chunk.Source,
					"source_uri":     chunk.SourceURI,
					"content_hash":   hash,
				},
				neo4j.EagerResultTransformer,
			)
			return false, err
		}
	}

	// Need to embed
	if len(chunk.Embedding) == 0 {
		embeddings, err := s.Embed([]string{chunk.Content})
		if err != nil {
			return false, fmt.Errorf("embed chunk %s: %w", chunk.ChunkID, err)
		}
		if len(embeddings) > 0 && len(embeddings[0]) > 0 {
			chunk.Embedding = embeddings[0]
		}
	}

	return true, s.Upsert(chunk)
}

// MarkSeen sets the seen_token on the given chunk IDs.
func (s *VectorStore) MarkSeen(chunkIDs []string, token string) error {
	if len(chunkIDs) == 0 {
		return nil
	}
	ctx := context.Background()
	_, err := neo4j.ExecuteQuery(ctx, s.driver,
		`UNWIND $chunk_ids AS cid
		 MATCH (c:Chunk {chunk_id: cid})
		 SET c.seen_token = $token`,
		map[string]any{"chunk_ids": chunkIDs, "token": token},
		neo4j.EagerResultTransformer,
	)
	return err
}

// SweepUnseen deletes chunks where seen_token != token for the given source.
// Returns the number of deleted chunks.
func (s *VectorStore) SweepUnseen(source, token string) (int, error) {
	ctx := context.Background()
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (c:Chunk {source: $source})
		 WHERE c.seen_token <> $token
		 WITH c DELETE c
		 RETURN count(*) AS deleted`,
		map[string]any{"source": source, "token": token},
		neo4j.EagerResultTransformer,
	)
	if err != nil {
		return 0, fmt.Errorf("neo4j sweep unseen: %w", err)
	}
	if len(result.Records) == 0 {
		return 0, nil
	}
	deleted, _, _ := neo4j.GetRecordValue[int64](result.Records[0], "deleted")
	return int(deleted), nil
}

// Close is a no-op — the driver is shared with GraphStore and closed there.
func (s *VectorStore) Close() error {
	return nil
}

// SetChunkStatus updates the status property of a Chunk node in Neo4j.
func (s *VectorStore) SetChunkStatus(chunkID, status string) error {
	ctx := context.Background()
	_, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (c:Chunk {chunk_id: $chunk_id})
		 SET c.status = $status`,
		map[string]any{"chunk_id": chunkID, "status": status},
		neo4j.EagerResultTransformer,
	)
	return err
}

// GetChunksByStatus returns chunk IDs with the given status, up to limit.
func (s *VectorStore) GetChunksByStatus(status string, limit int) ([]string, error) {
	ctx := context.Background()
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (c:Chunk {status: $status})
		 RETURN c.chunk_id AS chunk_id
		 LIMIT $limit`,
		map[string]any{"status": status, "limit": limit},
		neo4j.EagerResultTransformer,
	)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, rec := range result.Records {
		id, _, _ := neo4j.GetRecordValue[string](rec, "chunk_id")
		ids = append(ids, id)
	}
	return ids, nil
}

// GetChunkContent returns the content text of a chunk by its ID.
func (s *VectorStore) GetChunkContent(chunkID string) (string, error) {
	ctx := context.Background()
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (c:Chunk {chunk_id: $chunk_id})
		 RETURN c.content AS content`,
		map[string]any{"chunk_id": chunkID},
		neo4j.EagerResultTransformer,
	)
	if err != nil {
		return "", err
	}
	if len(result.Records) == 0 {
		return "", fmt.Errorf("chunk not found: %s", chunkID)
	}
	content, _, _ := neo4j.GetRecordValue[string](result.Records[0], "content")
	return content, nil
}
