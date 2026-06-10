package model

// Chunk represents a vector database record (vdb table).
type Chunk struct {
	ChunkID   string    `json:"chunk_id"`
	Embedding []float32 `json:"embedding,omitempty"`
	Metadata  string    `json:"metadata"` // JSON string stored as-is
	Source    string    `json:"source"`
}
