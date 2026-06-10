package model

// Node represents a knowledge graph node.
// JSON tags match the DuckDB nodes table schema for compatibility.
type Node struct {
	NodeID      string   `json:"node_id"`
	EntityType  string   `json:"entity_type"`
	Description string   `json:"description"`
	Source      string   `json:"source"`
	Category    string   `json:"category"`
	Confidence  float64  `json:"confidence"`
	SourceURI   string   `json:"source_uri"`
	CreatedBy   string   `json:"created_by"`
	Aliases     []string `json:"aliases"`
	MergeCount  int      `json:"merge_count"`
	ValidFrom   string   `json:"valid_from"`
	ValidUntil  string   `json:"valid_until"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
	Provenance  string   `json:"provenance_json"` // JSON string stored as-is
}
