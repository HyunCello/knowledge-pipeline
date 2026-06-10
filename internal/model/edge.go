package model

// Edge represents a knowledge graph edge (relationship).
type Edge struct {
	EdgeID       string  `json:"id"`
	SourceID     string  `json:"source_id"`
	TargetID     string  `json:"target_id"`
	Relation     string  `json:"relation"`
	Description  string  `json:"description"`
	Weight       float64 `json:"weight"`
	Source       string  `json:"source"`
	Category     string  `json:"category"`
	Confidence   float64 `json:"confidence"`
	SourceURI    string  `json:"source_uri"`
	CreatedBy    string  `json:"created_by"`
	Provenance   string  `json:"provenance"` // JSON string stored as-is
	ValidFrom    string  `json:"valid_from"`
	ValidTo      string  `json:"valid_to"`
	CreatedAt    string  `json:"created_at,omitempty"`
	UpdatedAt    string  `json:"updated_at,omitempty"`
}
