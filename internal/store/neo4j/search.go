package neo4j

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hyuncello/kg/internal/store"
	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
)

// Compile-time assertion that GraphStore implements store.SearchStore.
var _ store.SearchStore = (*GraphStore)(nil)

// --- For graph_search.go ---

// SearchNodesByKeywords uses Neo4j full-text index (Lucene) to find matching
// Entity nodes. Returns BM25 scores from Lucene — no Go-side scoring needed.
// fulltext 결과 후 group_id로 필터링하여 해당 에이전트 그룹의 노드만 반환한다.
func (s *GraphStore) SearchNodesByKeywords(keywords []string, topK int) ([]store.NodeMatch, error) {
	if len(keywords) == 0 {
		return nil, nil
	}
	ctx := context.Background()
	// Build Lucene query: "kw1 OR kw2 OR ..."
	query := strings.Join(keywords, " OR ")
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`CALL db.index.fulltext.queryNodes('entity_fts', $query)
		 YIELD node, score
		 WHERE node.group_id = $group_id
		 RETURN node.id AS id, node.type AS type, node.description AS description,
		        node.source AS source, node.category AS category, node.confidence AS confidence,
		        score
		 ORDER BY score DESC
		 LIMIT $limit`,
		map[string]any{"query": query, "limit": topK, "group_id": s.groupIDOrDefault()},
		neo4j.EagerResultTransformer)
	if err != nil {
		return nil, fmt.Errorf("neo4j fulltext entity search: %w", err)
	}
	var matches []store.NodeMatch
	for _, rec := range result.Records {
		var m store.NodeMatch
		m.ID, _, _ = neo4j.GetRecordValue[string](rec, "id")
		m.Type, _, _ = neo4j.GetRecordValue[string](rec, "type")
		m.Description, _, _ = neo4j.GetRecordValue[string](rec, "description")
		m.Source, _, _ = neo4j.GetRecordValue[string](rec, "source")
		m.Category, _, _ = neo4j.GetRecordValue[string](rec, "category")
		if v, _, e := neo4j.GetRecordValue[float64](rec, "confidence"); e == nil {
			m.Confidence = v
		}
		if v, _, e := neo4j.GetRecordValue[float64](rec, "score"); e == nil {
			m.Score = v
		}
		matches = append(matches, m)
	}
	return matches, nil
}

// GetNodeEdges returns up to topK edges connected to the given node.
// group_id로 노드를 필터링하고, temporal 필터로 현재 유효한 엣지만 반환한다.
func (s *GraphStore) GetNodeEdges(nodeID string, topK int) ([]store.EdgeMatch, error) {
	ctx := context.Background()
	cypher := `
		MATCH (n:Entity {id: $nodeID, group_id: $group_id})-[r]-(m:Entity)
		WHERE (r.valid_to IS NULL OR r.valid_to = '' OR r.valid_to > $now)
		RETURN r.id AS edgeID, startNode(r).id AS sourceID, endNode(r).id AS targetID,
		       r.relation AS relation, r.description AS description,
		       r.weight AS weight, r.category AS category,
		       r.confidence AS confidence, r.created_by AS created_by
		LIMIT $limit`
	result, err := neo4j.ExecuteQuery(ctx, s.driver, cypher,
		map[string]any{"nodeID": nodeID, "limit": topK, "group_id": s.groupIDOrDefault(), "now": time.Now().UTC().Format(time.RFC3339)},
		neo4j.EagerResultTransformer)
	if err != nil {
		return nil, fmt.Errorf("neo4j get node edges: %w", err)
	}
	var matches []store.EdgeMatch
	for _, rec := range result.Records {
		var m store.EdgeMatch
		m.EdgeID, _, _ = neo4j.GetRecordValue[string](rec, "edgeID")
		m.SourceID, _, _ = neo4j.GetRecordValue[string](rec, "sourceID")
		m.TargetID, _, _ = neo4j.GetRecordValue[string](rec, "targetID")
		m.Relation, _, _ = neo4j.GetRecordValue[string](rec, "relation")
		m.Description, _, _ = neo4j.GetRecordValue[string](rec, "description")
		m.Category, _, _ = neo4j.GetRecordValue[string](rec, "category")
		if v, _, e := neo4j.GetRecordValue[float64](rec, "weight"); e == nil {
			m.Weight = v
		}
		if v, _, e := neo4j.GetRecordValue[float64](rec, "confidence"); e == nil {
			m.Confidence = v
		}
		m.CreatedBy, _, _ = neo4j.GetRecordValue[string](rec, "created_by")
		matches = append(matches, m)
	}
	return matches, nil
}

// GetNodeDescByID returns the description of a node by ID, falling back to the id.
func (s *GraphStore) GetNodeDescByID(nodeID string) (string, error) {
	ctx := context.Background()
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (e:Entity {id: $id}) RETURN e.description AS description LIMIT 1`,
		map[string]any{"id": nodeID},
		neo4j.EagerResultTransformer)
	if err != nil || len(result.Records) == 0 {
		return nodeID, nil
	}
	desc, _, _ := neo4j.GetRecordValue[string](result.Records[0], "description")
	if desc == "" {
		return nodeID, nil
	}
	return desc, nil
}

// SearchNodesByKeywords2Hop uses fulltext to find matching nodes, then
// traverses 2 hops in a single Cypher query.
// fulltext 결과 후 group_id로 필터링하고, temporal 필터로 현재 유효한 엣지만 반환한다.
func (s *GraphStore) SearchNodesByKeywords2Hop(keywords []string, topK int) ([]store.Hop2Match, error) {
	if len(keywords) == 0 {
		return nil, nil
	}
	ctx := context.Background()
	query := strings.Join(keywords, " OR ")
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`CALL db.index.fulltext.queryNodes('entity_fts', $query)
		 YIELD node, score
		 WITH node, score
		 WHERE node.group_id = $group_id
		 MATCH (node)-[r1:RELATES_TO]-(mid:Entity)-[r2:RELATES_TO]-(n3:Entity)
		 WHERE n3.id <> node.id
		       AND (r1.valid_to IS NULL OR r1.valid_to = '' OR r1.valid_to > $now)
		       AND (r2.valid_to IS NULL OR r2.valid_to = '' OR r2.valid_to > $now)
		 RETURN DISTINCT n3.id AS nodeID, n3.type AS type, n3.description AS description,
		        n3.source AS source, n3.confidence AS confidence,
		        r2.id AS edgeID, startNode(r2).id AS edgeSrc, endNode(r2).id AS edgeTgt,
		        r2.relation AS relation, r2.weight AS weight,
		        r1.relation AS hop1Relation, mid.id AS intermediateID
		 LIMIT $limit`,
		map[string]any{"query": query, "limit": topK, "group_id": s.groupIDOrDefault(), "now": time.Now().UTC().Format(time.RFC3339)},
		neo4j.EagerResultTransformer)
	if err != nil {
		return nil, fmt.Errorf("neo4j fulltext 2-hop search: %w", err)
	}
	var matches []store.Hop2Match
	for _, rec := range result.Records {
		var m store.Hop2Match
		m.NodeID, _, _ = neo4j.GetRecordValue[string](rec, "nodeID")
		m.Type, _, _ = neo4j.GetRecordValue[string](rec, "type")
		m.Description, _, _ = neo4j.GetRecordValue[string](rec, "description")
		m.Source, _, _ = neo4j.GetRecordValue[string](rec, "source")
		if v, _, e := neo4j.GetRecordValue[float64](rec, "confidence"); e == nil {
			m.Confidence = v
		}
		m.EdgeID, _, _ = neo4j.GetRecordValue[string](rec, "edgeID")
		m.EdgeSrc, _, _ = neo4j.GetRecordValue[string](rec, "edgeSrc")
		m.EdgeTgt, _, _ = neo4j.GetRecordValue[string](rec, "edgeTgt")
		m.Relation, _, _ = neo4j.GetRecordValue[string](rec, "relation")
		if v, _, e := neo4j.GetRecordValue[float64](rec, "weight"); e == nil {
			m.Weight = v
		}
		m.Hop1Relation, _, _ = neo4j.GetRecordValue[string](rec, "hop1Relation")
		m.IntermediateID, _, _ = neo4j.GetRecordValue[string](rec, "intermediateID")
		matches = append(matches, m)
	}
	return matches, nil
}

// --- For keyword_search.go ---

// SearchVDBByKeywords uses Neo4j full-text index (Lucene) to search Chunk content.
// Returns BM25 scores from Lucene — no Go-side scoring needed.
func (s *GraphStore) SearchVDBByKeywords(keywords []string, topK int) ([]store.VDBMatch, error) {
	if len(keywords) == 0 {
		return nil, nil
	}
	ctx := context.Background()
	query := strings.Join(keywords, " OR ")
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`CALL db.index.fulltext.queryNodes('chunk_fts', $query)
		 YIELD node, score
		 RETURN node.chunk_id AS chunk_id, node.source AS source, node.source_uri AS source_uri,
		        node.content AS content, node.doc_id AS doc_id,
		        size(split(node.content, ' ')) AS doc_len,
		        score
		 ORDER BY score DESC
		 LIMIT $limit`,
		map[string]any{"query": query, "limit": topK * 3},
		neo4j.EagerResultTransformer)
	if err != nil {
		return nil, fmt.Errorf("neo4j fulltext chunk search: %w", err)
	}
	var matches []store.VDBMatch
	for _, rec := range result.Records {
		var m store.VDBMatch
		m.ChunkID, _, _ = neo4j.GetRecordValue[string](rec, "chunk_id")
		m.Source, _, _ = neo4j.GetRecordValue[string](rec, "source")
		m.SourceURI, _, _ = neo4j.GetRecordValue[string](rec, "source_uri")
		m.Content, _, _ = neo4j.GetRecordValue[string](rec, "content")
		m.DocID, _, _ = neo4j.GetRecordValue[string](rec, "doc_id")
		if v, _, e := neo4j.GetRecordValue[int64](rec, "doc_len"); e == nil {
			m.DocLen = int(v)
		}
		if m.DocLen == 0 {
			m.DocLen = 1
		}
		if v, _, e := neo4j.GetRecordValue[float64](rec, "score"); e == nil {
			m.Score = v
		}
		matches = append(matches, m)
	}
	return matches, nil
}

// --- For community.go ---

// GetAllEdgesForGraph loads all edges for community detection.
func (s *GraphStore) GetAllEdgesForGraph() ([]store.EdgeForGraph, error) {
	ctx := context.Background()
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (a:Entity)-[r:RELATES_TO]->(b:Entity)
		 RETURN a.id AS sourceID, b.id AS targetID, r.weight AS weight`,
		nil, neo4j.EagerResultTransformer)
	if err != nil {
		return nil, fmt.Errorf("neo4j get all edges: %w", err)
	}
	var edges []store.EdgeForGraph
	for _, rec := range result.Records {
		var e store.EdgeForGraph
		e.SourceID, _, _ = neo4j.GetRecordValue[string](rec, "sourceID")
		e.TargetID, _, _ = neo4j.GetRecordValue[string](rec, "targetID")
		if v, _, err := neo4j.GetRecordValue[float64](rec, "weight"); err == nil {
			e.Weight = v
		}
		if e.Weight == 0 {
			e.Weight = 1.0
		}
		edges = append(edges, e)
	}
	return edges, nil
}

// ClearAndSaveCommunities deletes existing communities + members and saves the given set.
func (s *GraphStore) ClearAndSaveCommunities(communities []store.CommunityData) error {
	ctx := context.Background()
	// Clear existing
	if _, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH ()-[r:HAS_MEMBER]->() DELETE r`, nil, neo4j.EagerResultTransformer); err != nil {
		return fmt.Errorf("clear community members: %w", err)
	}
	if _, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (c:Community) DETACH DELETE c`, nil, neo4j.EagerResultTransformer); err != nil {
		return fmt.Errorf("clear communities: %w", err)
	}
	// Insert new
	for _, c := range communities {
		_, err := neo4j.ExecuteQuery(ctx, s.driver,
			`CREATE (cm:Community {id: $id, level: $level, parent_id: $parent_id,
			   node_count: $node_count, edge_count: $edge_count, modularity: $modularity,
			   created_at: $created_at})`,
			map[string]any{
				"id":         c.ID,
				"level":      c.Level,
				"parent_id":  c.ParentID,
				"node_count": c.NodeCount,
				"edge_count": c.EdgeCount,
				"modularity": c.Modularity,
				"created_at": time.Now().Unix(),
			},
			neo4j.EagerResultTransformer)
		if err != nil {
			return fmt.Errorf("create community %d: %w", c.ID, err)
		}
		// Link members
		for _, nodeID := range c.Nodes {
			_, err := neo4j.ExecuteQuery(ctx, s.driver,
				`MATCH (cm:Community {id: $comm_id}), (e:Entity {id: $node_id})
				 CREATE (cm)-[:HAS_MEMBER]->(e)`,
				map[string]any{"comm_id": c.ID, "node_id": nodeID},
				neo4j.EagerResultTransformer)
			if err != nil {
				return fmt.Errorf("link member %s→%d: %w", nodeID, c.ID, err)
			}
		}
	}
	return nil
}

// GetCommunityMembers returns the node IDs that belong to a community.
func (s *GraphStore) GetCommunityMembers(communityID int) ([]string, error) {
	ctx := context.Background()
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (:Community {id: $comm_id})-[:HAS_MEMBER]->(e:Entity)
		 RETURN e.id AS node_id ORDER BY e.id`,
		map[string]any{"comm_id": communityID},
		neo4j.EagerResultTransformer)
	if err != nil {
		return nil, fmt.Errorf("neo4j get community members: %w", err)
	}
	var members []string
	for _, rec := range result.Records {
		if id, _, _ := neo4j.GetRecordValue[string](rec, "node_id"); id != "" {
			members = append(members, id)
		}
	}
	return members, nil
}

// ListAllCommunities returns all communities (without member lists).
func (s *GraphStore) ListAllCommunities() ([]store.CommunityData, error) {
	ctx := context.Background()
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (c:Community)
		 RETURN c.id AS id, c.level AS level, c.parent_id AS parent_id,
		        c.node_count AS node_count, c.edge_count AS edge_count,
		        c.modularity AS modularity
		 ORDER BY c.node_count DESC`,
		nil, neo4j.EagerResultTransformer)
	if err != nil {
		return nil, fmt.Errorf("neo4j list communities: %w", err)
	}
	var communities []store.CommunityData
	for _, rec := range result.Records {
		var c store.CommunityData
		if v, _, e := neo4j.GetRecordValue[int64](rec, "id"); e == nil {
			c.ID = int(v)
		}
		if v, _, e := neo4j.GetRecordValue[int64](rec, "level"); e == nil {
			c.Level = int(v)
		}
		if v, _, e := neo4j.GetRecordValue[int64](rec, "parent_id"); e == nil {
			c.ParentID = int(v)
		}
		if v, _, e := neo4j.GetRecordValue[int64](rec, "node_count"); e == nil {
			c.NodeCount = int(v)
		}
		if v, _, e := neo4j.GetRecordValue[int64](rec, "edge_count"); e == nil {
			c.EdgeCount = int(v)
		}
		if v, _, e := neo4j.GetRecordValue[float64](rec, "modularity"); e == nil {
			c.Modularity = v
		}
		communities = append(communities, c)
	}
	return communities, nil
}

// SearchCommunitiesByKeywords uses fulltext to find entities matching keywords,
// then finds communities containing those entities.
// fulltext 결과 후 group_id로 필터링하여 해당 에이전트 그룹의 커뮤니티만 반환한다.
func (s *GraphStore) SearchCommunitiesByKeywords(keywords []string, topK int) ([]store.CommunityMatch, error) {
	if len(keywords) == 0 {
		return nil, nil
	}
	ctx := context.Background()
	query := strings.Join(keywords, " OR ")
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`CALL db.index.fulltext.queryNodes('entity_fts', $query)
		 YIELD node, score
		 WITH node
		 WHERE node.group_id = $group_id
		 MATCH (c:Community)-[:HAS_MEMBER]->(node)
		 WITH DISTINCT c
		 RETURN c.id AS community_id, c.node_count AS node_count,
		        c.edge_count AS edge_count, c.modularity AS modularity
		 ORDER BY c.node_count DESC
		 LIMIT $limit`,
		map[string]any{"query": query, "limit": topK, "group_id": s.groupIDOrDefault()},
		neo4j.EagerResultTransformer)
	if err != nil {
		return nil, fmt.Errorf("neo4j fulltext community search: %w", err)
	}
	var matches []store.CommunityMatch
	for _, rec := range result.Records {
		var m store.CommunityMatch
		if v, _, e := neo4j.GetRecordValue[int64](rec, "community_id"); e == nil {
			m.CommunityID = int(v)
		}
		if v, _, e := neo4j.GetRecordValue[int64](rec, "node_count"); e == nil {
			m.NodeCount = int(v)
		}
		if v, _, e := neo4j.GetRecordValue[int64](rec, "edge_count"); e == nil {
			m.EdgeCount = int(v)
		}
		if v, _, e := neo4j.GetRecordValue[float64](rec, "modularity"); e == nil {
			m.Modularity = v
		}
		// Fetch members
		m.Members, _ = s.GetCommunityMembers(m.CommunityID)
		// Fetch report title/summary
		m.Title, m.Summary, _ = s.GetCommunityReportTitleSummary(m.CommunityID)
		matches = append(matches, m)
	}
	return matches, nil
}

// --- For temporal_search.go ---

// SearchNodesByTimeRange finds nodes whose valid_from/valid_to overlap with
// the given [start, end] range. Uses Cypher range filtering on valid_from/valid_to.
// group_id로 필터링하여 해당 에이전트 그룹의 노드만 반환한다.
//
// Matching logic (Hindsight-style overlap):
//   node overlaps range if: valid_from <= end AND (valid_to is empty OR valid_to >= start)
//
// Scoring: temporal proximity — closer to the query range midpoint = higher score.
func (s *GraphStore) SearchNodesByTimeRange(start, end string, topK int) ([]store.NodeMatch, error) {
	if start == "" || end == "" {
		return nil, nil
	}
	ctx := context.Background()
	// Parse the query range midpoint for proximity scoring
	queryMid, err := time.Parse("2006-01-02", start)
	if err != nil {
		queryMid = time.Now().UTC()
	}
	queryMidStr := queryMid.Format("2006-01-02")

	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (e:Entity {group_id: $group_id})
		 WHERE e.valid_from IS NOT NULL AND e.valid_from <> ''
		       AND e.valid_from <= $end
		       AND (e.valid_to IS NULL OR e.valid_to = '' OR e.valid_to >= $start)
		 RETURN e.id AS id, e.type AS type, e.description AS description,
		        e.source AS source, e.category AS category, e.confidence AS confidence,
		        e.valid_from AS valid_from, e.valid_to AS valid_to
		 ORDER BY
		   CASE
		     WHEN e.valid_to IS NULL OR e.valid_to = '' THEN abs(duration.inDays(date($query_mid), date(left(e.valid_from, 10))).days)
		     ELSE abs(duration.inDays(date($query_mid), date(left(e.valid_from, 10))).days)
		   END ASC
		 LIMIT $limit`,
		map[string]any{
			"start":      start,
			"end":        end,
			"limit":      topK,
			"group_id":   s.groupIDOrDefault(),
			"query_mid":  queryMidStr,
		},
		neo4j.EagerResultTransformer)
	if err != nil {
		return nil, fmt.Errorf("neo4j temporal search: %w", err)
	}
	var matches []store.NodeMatch
	for _, rec := range result.Records {
		var m store.NodeMatch
		m.ID, _, _ = neo4j.GetRecordValue[string](rec, "id")
		m.Type, _, _ = neo4j.GetRecordValue[string](rec, "type")
		m.Description, _, _ = neo4j.GetRecordValue[string](rec, "description")
		m.Source, _, _ = neo4j.GetRecordValue[string](rec, "source")
		m.Category, _, _ = neo4j.GetRecordValue[string](rec, "category")
		if v, _, e := neo4j.GetRecordValue[float64](rec, "confidence"); e == nil {
			m.Confidence = v
		}
		// Score: inverse temporal proximity (closer = higher)
		// We'll compute a 0-1 score based on how close valid_from is to query midpoint
		validFrom, _, _ := neo4j.GetRecordValue[string](rec, "valid_from")
		if validFrom != "" {
			// Handle both "YYYY-MM-DD" and "YYYY-MM-DDTHH:MM:SS.###Z" formats
			datePart := validFrom
			if len(datePart) > 10 {
				datePart = datePart[:10]
			}
			nodeDate, err := time.Parse("2006-01-02", datePart)
			if err == nil {
				daysDiff := queryMid.Sub(nodeDate).Hours() / 24
				if daysDiff < 0 {
					daysDiff = -daysDiff
				}
				// Score decays with distance: 1.0 at 0 days, 0.5 at 180 days, ~0.1 at 365 days
				m.Score = 1.0 / (1.0 + daysDiff/180.0)
			}
		}
		matches = append(matches, m)
	}
	return matches, nil
}

// --- For consolidate.go ---

// FindNodesByName finds nodes matching the given name (exact id, name, or alias).
// Used by consolidation to find existing nodes for the same entity.
func (s *GraphStore) FindNodesByName(name string, topK int) ([]store.NodeMatch, error) {
	if name == "" {
		return nil, nil
	}
	ctx := context.Background()
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (e:Entity)
		 WHERE e.group_id = $group_id
		   AND (e.id = $name OR e.name = $name OR $name IN e.aliases)
		 RETURN e.id AS id, e.type AS type, e.description AS description,
		        e.source AS source, e.category AS category, e.confidence AS confidence
		 LIMIT $limit`,
		map[string]any{"name": name, "limit": topK, "group_id": s.groupIDOrDefault()},
		neo4j.EagerResultTransformer)
	if err != nil {
		return nil, fmt.Errorf("neo4j find nodes by name: %w", err)
	}
	var matches []store.NodeMatch
	for _, rec := range result.Records {
		var m store.NodeMatch
		m.ID, _, _ = neo4j.GetRecordValue[string](rec, "id")
		m.Type, _, _ = neo4j.GetRecordValue[string](rec, "type")
		m.Description, _, _ = neo4j.GetRecordValue[string](rec, "description")
		m.Source, _, _ = neo4j.GetRecordValue[string](rec, "source")
		m.Category, _, _ = neo4j.GetRecordValue[string](rec, "category")
		if v, _, e := neo4j.GetRecordValue[float64](rec, "confidence"); e == nil {
			m.Confidence = v
		}
		matches = append(matches, m)
	}
	return matches, nil
}

// UpdateNodeDescription updates the description of a node by ID.
// Used by consolidation to merge descriptions.
func (s *GraphStore) UpdateNodeDescription(nodeID, description string) error {
	ctx := context.Background()
	_, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (e:Entity {id: $id, group_id: $group_id})
		 SET e.description = $description`,
		map[string]any{"id": nodeID, "description": description, "group_id": s.groupIDOrDefault()},
		neo4j.EagerResultTransformer)
	if err != nil {
		return fmt.Errorf("neo4j update node description: %w", err)
	}
	return nil
}

// SetNodeConflictResolution sets the conflict_resolution and adjusts confidence
// on a node where contradictory evidence was found.
func (s *GraphStore) SetNodeConflictResolution(nodeID, conflictResolution string, newConfidence float64) error {
	ctx := context.Background()
	_, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (e:Entity {id: $id, group_id: $group_id})
		 SET e.conflict_resolution = $conflict_resolution,
		     e.confidence = $confidence`,
		map[string]any{
			"id":                  nodeID,
			"conflict_resolution": conflictResolution,
			"confidence":          newConfidence,
			"group_id":            s.groupIDOrDefault(),
		},
		neo4j.EagerResultTransformer)
	if err != nil {
		return fmt.Errorf("neo4j set conflict resolution: %w", err)
	}
	return nil
}

// --- For epistemic labels (P3) ---

// SetEpistemicLabel adds an epistemic label (:Fact, :Inference, :Observation)
// to a node by ID. The label is sanitized to Neo4j's label naming rules
// (alphanumeric + underscore). Used during ingest to classify nodes by
// provenance — Hindsight's 4-network epistemic clarity (arxiv 2512.12818, §3.1).
//
// Mapping:
//   - slack_ingest, linear_ingest, hermes → :Fact (extracted from source)
//   - llm → :Inference (LLM-inferred)
//   - consolidation result → :Observation (synthesized from multiple facts)
func (s *GraphStore) SetEpistemicLabel(nodeID, label string) error {
	if label == "" {
		return nil
	}
	// Sanitize label — Neo4j labels must be alphanumeric + underscore
	sanitized := sanitizeLabel(label)
	if sanitized == "" {
		return fmt.Errorf("invalid epistemic label: %q", label)
	}
	ctx := context.Background()
	_, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (e:Entity {id: $id, group_id: $group_id})
		 SET e:`+sanitized,
		map[string]any{"id": nodeID, "group_id": s.groupIDOrDefault()},
		neo4j.EagerResultTransformer)
	if err != nil {
		return fmt.Errorf("neo4j set epistemic label: %w", err)
	}
	return nil
}

// sanitizeLabel ensures a label name is valid for Neo4j (alphanumeric + underscore).
// Preserves case — Neo4j labels are case-insensitive but we keep the original
// casing (e.g., "Inference" not "INFERENCE") for consistency with manual labels.
func sanitizeLabel(label string) string {
	var b strings.Builder
	for _, c := range label {
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// --- For community_report.go ---

// ClearAndSaveCommunityReports replaces all community reports with the given set.
func (s *GraphStore) ClearAndSaveCommunityReports(reports []store.CommunityReportData) error {
	ctx := context.Background()
	// Clear existing
	if _, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH ()-[r:HAS_REPORT]->() DELETE r`, nil, neo4j.EagerResultTransformer); err != nil {
		return fmt.Errorf("clear community report links: %w", err)
	}
	if _, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (r:CommunityReport) DETACH DELETE r`, nil, neo4j.EagerResultTransformer); err != nil {
		return fmt.Errorf("clear community reports: %w", err)
	}
	for _, r := range reports {
		_, err := neo4j.ExecuteQuery(ctx, s.driver,
			`CREATE (cr:CommunityReport {community_id: $community_id, title: $title,
			   summary: $summary, key_entities: $key_entities, created_at: $created_at})
			 WITH cr
			 MATCH (c:Community {id: $community_id})
			 CREATE (c)-[:HAS_REPORT]->(cr)`,
			map[string]any{
				"community_id": r.CommunityID,
				"title":        r.Title,
				"summary":      r.Summary,
				"key_entities": r.KeyEntities,
				"created_at":   time.Now().Unix(),
			},
			neo4j.EagerResultTransformer)
		if err != nil {
			return fmt.Errorf("create community report %d: %w", r.CommunityID, err)
		}
	}
	return nil
}

// GetCommunityReportTitleSummary returns the title and summary for a community.
func (s *GraphStore) GetCommunityReportTitleSummary(communityID int) (string, string, error) {
	ctx := context.Background()
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (:Community {id: $comm_id})-[:HAS_REPORT]->(cr:CommunityReport)
		 RETURN cr.title AS title, cr.summary AS summary LIMIT 1`,
		map[string]any{"comm_id": communityID},
		neo4j.EagerResultTransformer)
	if err != nil {
		return "", "", err
	}
	if len(result.Records) == 0 {
		return "", "", nil
	}
	title, _, _ := neo4j.GetRecordValue[string](result.Records[0], "title")
	summary, _, _ := neo4j.GetRecordValue[string](result.Records[0], "summary")
	return title, summary, nil
}
