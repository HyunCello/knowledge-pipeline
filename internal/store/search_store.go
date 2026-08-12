package store

// SearchStore extends GraphStore with the search-specific operations that the
// query package needs. Both DuckDBGraphStore and Neo4jGraphStore implement it
// so the query package can be backend-agnostic.
type SearchStore interface {
	GraphStore

	// --- For graph_search.go ---

	// SearchNodesByKeywords finds nodes whose id, description, type, or aliases
	// contain any of the given keywords (case-insensitive). Returns up to topK matches.
	SearchNodesByKeywords(keywords []string, topK int) ([]NodeMatch, error)

	// GetNodeEdges returns up to topK edges connected to the given node (either
	// as source or target).
	GetNodeEdges(nodeID string, topK int) ([]EdgeMatch, error)

	// GetNodeDescByID returns the description of a node by ID, falling back to
	// the id itself if the description is empty or the node is missing.
	GetNodeDescByID(nodeID string) (string, error)

	// SearchNodesByKeywords2Hop finds nodes matching keywords and traverses 2 hops.
	SearchNodesByKeywords2Hop(keywords []string, topK int) ([]Hop2Match, error)

	// --- For keyword_search.go ---

	// SearchVDBByKeywords searches the vector DB (chunk content) for documents
	// matching any of the keywords. Returns up to topK*3 candidates with their
	// word-count (doc_len) for BM25 scoring.
	SearchVDBByKeywords(keywords []string, topK int) ([]VDBMatch, error)

	// --- For community.go ---

	// GetAllEdgesForGraph loads all edges (source_id, target_id, weight) for
	// community detection (Louvain).
	GetAllEdgesForGraph() ([]EdgeForGraph, error)

	// ClearAndSaveCommunities deletes existing communities + members and saves
	// the given communities.
	ClearAndSaveCommunities(communities []CommunityData) error

	// GetCommunityMembers returns the node IDs that belong to a community.
	GetCommunityMembers(communityID int) ([]string, error)

	// ListAllCommunities returns all communities (without member lists).
	ListAllCommunities() ([]CommunityData, error)

	// SearchCommunitiesByKeywords finds communities containing nodes that match
	// the keywords. Returns up to topK community matches (with members + report).
	SearchCommunitiesByKeywords(keywords []string, topK int) ([]CommunityMatch, error)

	// --- For temporal_search.go ---

	// SearchNodesByTimeRange finds nodes whose valid_from/valid_to overlap with
	// the given [start, end] range. Returns up to topK matches, sorted by temporal
	// proximity to the query range midpoint.
	SearchNodesByTimeRange(start, end string, topK int) ([]NodeMatch, error)

	// --- For consolidate.go ---

	// FindNodesByName finds nodes matching the given name (exact or alias).
	// Used by consolidation to find existing nodes for the same entity.
	FindNodesByName(name string, topK int) ([]NodeMatch, error)

	// UpdateNodeDescription updates the description of a node by ID.
	// Used by consolidation to merge descriptions.
	UpdateNodeDescription(nodeID, description string) error

	// SetNodeConflictResolution sets the conflict_resolution and adjusts confidence
	// on a node where contradictory evidence was found.
	SetNodeConflictResolution(nodeID, conflictResolution string, newConfidence float64) error

	// --- For epistemic labels (P3) ---

	// SetEpistemicLabel adds an epistemic label (:Fact, :Inference, :Observation)
	// to a node by ID. Used during ingest to classify nodes by provenance.
	SetEpistemicLabel(nodeID, label string) error

	// --- For community_report.go ---

	// ClearAndSaveCommunityReports replaces all community reports with the given set.
	ClearAndSaveCommunityReports(reports []CommunityReportData) error

	// GetCommunityReportTitleSummary returns the title and summary for a community.
	GetCommunityReportTitleSummary(communityID int) (title, summary string, err error)
}

// NodeMatch is a lightweight node match for graph search.
type NodeMatch struct {
	ID          string
	Type        string
	Description string
	Source      string
	Category    string
	Confidence  float64
	Score       float64 // BM25 score from fulltext index (0 for DuckDB)
}

// EdgeMatch is a lightweight edge match for graph search.
type EdgeMatch struct {
	EdgeID      string
	SourceID    string
	TargetID    string
	Relation    string
	Description string
	Category    string
	Weight      float64
	Confidence  float64 // LLM confidence (0-1)
	CreatedBy   string // "llm" | "slack_ingest" | "hermes" — trust provenance
}

// Hop2Match is a 2-hop traversal match for graph search.
type Hop2Match struct {
	NodeID         string
	Type           string
	Description    string
	Source         string
	Confidence     float64
	Weight         float64
	EdgeID         string
	EdgeSrc        string
	EdgeTgt        string
	Relation       string
	Hop1Relation   string
	IntermediateID string
}

// VDBMatch is a vector DB content match for keyword search.
type VDBMatch struct {
	ChunkID   string
	Source    string
	SourceURI string
	Content   string
	DocID     string
	DocLen    int
	Score     float64 // BM25 score from fulltext index (0 for DuckDB)
}

// EdgeForGraph is an edge loaded for community detection.
type EdgeForGraph struct {
	SourceID string
	TargetID string
	Weight   float64
}

// CommunityData is a community to persist.
type CommunityData struct {
	ID         int
	Level      int
	ParentID   int
	NodeCount  int
	EdgeCount  int
	Modularity float64
	Nodes      []string
}

// CommunityMatch is a community search result (with members + report).
type CommunityMatch struct {
	CommunityID int
	NodeCount   int
	EdgeCount   int
	Modularity  float64
	Members     []string
	Title       string
	Summary     string
}

// CommunityReportData is a community report to persist.
type CommunityReportData struct {
	CommunityID int
	Title       string
	Summary     string
	KeyEntities string // JSON string
}
