package model

// SearchResult represents a single search result from any search mode.
type SearchResult struct {
	DocID     string         `json:"doc_id"`
	Content   string         `json:"content"`
	Score     float64        `json:"score"`
	Source    string         `json:"source"` // "vector" | "graph" | "keyword"
	Metadata  map[string]any `json:"metadata,omitempty"`
}

// QueryResult is the combined result from 4-way RRF search.
type QueryResult struct {
	Answer         string         `json:"answer,omitempty"`
	SearchResults  []SearchResult `json:"search_results"`
	VectorCount    int            `json:"vector_count"`
	KGCount        int            `json:"kg_count"`
	KeywordCount   int            `json:"keyword_count"`
	CommunityCount int            `json:"community_count"`
	TemporalCount  int            `json:"temporal_count"`
	SearchOnly     bool           `json:"search_only"`
	// Non-fatal error messages from individual search modes
	GraphErr     string `json:"graph_err,omitempty"`
	VectorErr    string `json:"vector_err,omitempty"`
	KeywordErr   string `json:"keyword_err,omitempty"`
	CommunityErr string `json:"community_err,omitempty"`
}

// HopResult represents a 1-hop or 2-hop graph traversal result.
type HopResult struct {
	NodeID         string  `json:"node_id"`
	Type           string  `json:"type"`
	Description    string  `json:"description"`
	Source         string  `json:"source"`
	Confidence     float64 `json:"confidence"`
	EdgeID         string  `json:"edge_id"`
	EdgeSourceID   string  `json:"edge_source_id"`
	EdgeTargetID   string  `json:"edge_target_id"`
	Relation       string  `json:"relation"`
	Weight         float64 `json:"weight"`
	EdgeDesc       string  `json:"edge_description,omitempty"`
	Hop            int     `json:"hop,omitempty"`
	Hop1Relation   string  `json:"hop1_relation,omitempty"`
	IntermediateID string  `json:"intermediate_id,omitempty"`
}

// GraphStats contains statistics about the knowledge graph.
type GraphStats struct {
	Nodes      int                       `json:"nodes"`
	Edges      int                       `json:"edges"`
	VDB        int                       `json:"vdb"`
	SourceDist map[string]map[string]int `json:"source_dist"`
}
