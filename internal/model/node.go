package model

// Node represents a knowledge graph node.
// Matches DuckDB nodes table:
//   id, type, description, source, category, confidence, rank,
//   created_by, source_uri, valid_from, valid_to,
//   provenance(JSON), aliases(VARCHAR[]), merge_count
type Node struct {
	NodeID      string   `json:"id"`
	EntityType  string   `json:"type"`
	Description string   `json:"description"`
	Source      string   `json:"source"`
	Category    string   `json:"category"`
	Confidence  float64  `json:"confidence"`
	Rank        string   `json:"rank"`
	CreatedBy   string   `json:"created_by"`
	SourceURI   string   `json:"source_uri"`
	ValidFrom   string   `json:"valid_from"`
	ValidTo     string   `json:"valid_to"`
	Provenance  string   `json:"provenance"` // JSON string stored as-is
	Aliases     []string `json:"aliases"`
	MergeCount  int      `json:"merge_count"`
}
