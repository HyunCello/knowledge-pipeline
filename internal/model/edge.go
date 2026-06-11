package model

// Edge represents a knowledge graph edge (relationship).
// Matches DuckDB edges table:
//   id, source_id, target_id, relation, description, weight, source, category,
//   confidence, rank, created_by, source_uri, valid_from, valid_to,
//   provenance(JSON), conflict_resolution, competing(JSON)
type Edge struct {
	EdgeID            string  `json:"id"`
	SourceID          string  `json:"source_id"`
	TargetID          string  `json:"target_id"`
	Relation          string  `json:"relation"`
	Description       string  `json:"description"`
	Weight            float64 `json:"weight"`
	Source            string  `json:"source"`
	Category          string  `json:"category"`
	Confidence        float64 `json:"confidence"`
	Rank              int     `json:"rank"`
	CreatedBy         string  `json:"created_by"`
	SourceURI         string  `json:"source_uri"`
	ValidFrom         string  `json:"valid_from"`
	ValidTo           string  `json:"valid_to"`
	Provenance        string  `json:"provenance"` // JSON string stored as-is
	ConflictResolution string `json:"conflict_resolution"`
	Competing         string `json:"competing"` // JSON string stored as-is
}
