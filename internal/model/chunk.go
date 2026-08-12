package model

import (
	"crypto/sha256"
	"encoding/hex"
)

// ContentHash computes SHA-256 hex digest of text.
// Used for incremental indexing: chunks with unchanged content skip re-embedding.
func ContentHash(text string) string {
	h := sha256.Sum256([]byte(text))
	return hex.EncodeToString(h[:])
}

// Chunk represents a vector database record (vdb table).
// Matches the DuckDB vdb table schema:
//   chunk_id (VARCHAR, PK), source_node_id (VARCHAR), source (VARCHAR),
//   content (TEXT), embedding FLOAT[1024], created_at (BIGINT),
//   doc_id (VARCHAR), chunk_index (INTEGER),
//   content_hash (VARCHAR), seen_token (VARCHAR)
type Chunk struct {
	ChunkID      string    `json:"chunk_id"`
	SourceNodeID string    `json:"source_node_id"`
	Source       string    `json:"source"`
	SourceURI    string    `json:"source_uri"`
	Content      string    `json:"content"`
	Embedding    []float32 `json:"embedding,omitempty"`
	CreatedAt    int64     `json:"created_at"`
	DocID        string    `json:"doc_id"`
	ChunkIndex   int       `json:"chunk_index"`
	ContentHash  string    `json:"content_hash,omitempty"`
	SeenToken    string    `json:"seen_token,omitempty"`

	// ValidFrom is the timestamp when the conversation/content occurred
	// (not when it was ingested). Used for temporal filtering in search.
	// Format: Slack TS string (e.g., "1718400000.000100")
	ValidFrom string `json:"valid_from,omitempty"`

	// References maps display names to source URIs for entity resolution.
	// Populated by source adapters (e.g., Slack author → slack://user/{id}).
	// Used by the entity resolver for Tier 0 (exact source URI match).
	// Not stored in DuckDB — only used during ingest pipeline.
	References map[string]string `json:"references,omitempty"`

	// ChannelName carries the source channel/group name for context-aware
	// disambiguation (e.g., "02_software" → 천영훈, "01_edie" → 이영훈).
	// Populated by source chunkers from SourceDoc.Meta["channel"].
	// Not stored in DuckDB — only used during ingest pipeline.
	ChannelName string `json:"channel_name,omitempty"`
}
