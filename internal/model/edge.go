package model

// Edge represents a knowledge graph edge (relationship).
// JSON tags match the DuckDB edges table schema for compatibility.
type Edge struct {
	EdgeID       string  `json:"edge_id"`
	SourceID     string  `json:"source_id"`
	TargetID     string  `json:"target_id"`
	Relation     string  `json:"relation"`
	Description  string  `json:"edge_description"`
	Weight       float64 `json:"weight"`
	Source       string  `json:"source"`
	Category     string  `json:"category"`
	Confidence   float64 `json:"confidence"`
	SourceURI    string  `json:"source_uri"`
	CreatedBy    string  `json:"created_by"`
	Provenance   string  `json:"provenance_json"` // JSON string stored as-is
	ValidFrom    string  `json:"valid_from"`
	ValidUntil   string  `json:"valid_until"`
	CreatedAt    string  `json:"created_at"`
	UpdatedAt    string  `json:"updated_at"`
}
