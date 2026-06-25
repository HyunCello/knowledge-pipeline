package model

// Node represents a knowledge graph node.
// Matches DuckDB nodes table:
//   id, type, description, source, category, confidence, rank,
//   created_by, source_uri, valid_from, valid_to,
//   provenance(JSON), aliases(VARCHAR[]), merge_count
//
// GroupID는 에이전트별 그래프 분리를 위한 네임스페이스 식별자.
// 빈 값 또는 "default"는 기본 그룹을 의미. Neo4j에만 저장되며,
// DuckDB fallback에서는 무시된다 (공유 지식).
type Node struct {
	NodeID      string   `json:"id"`
	Name        string   `json:"name"`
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
	GroupID     string   `json:"group_id"` // 에이전트별 그래프 네임스페이스 (기본 "default")
}
