package model

// Node represents a knowledge graph node.
type Node struct {
	NodeID      string   `json:"id"`
	EntityType  string   `json:"type"`
	Description string   `json:"description"`
	Source      string   `json:"source"`
	Category    string   `json:"category"`
	Confidence  float64  `json:"confidence"`
	SourceURI   string   `json:"source_uri"`
	CreatedBy   string   `json:"created_by"`
	Aliases     []string `json:"aliases"`
	MergeCount  int      `json:"merge_count"`
	ValidFrom   string   `json:"valid_from"`
	ValidTo     string   `json:"valid_to"`
	CreatedAt   string   `json:"created_at,omitempty"`
	UpdatedAt   string   `json:"updated_at,omitempty"`
	Provenance  string   `json:"provenance"` // JSON string stored as-is
}
