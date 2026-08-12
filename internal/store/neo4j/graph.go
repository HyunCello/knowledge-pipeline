package neo4j

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/hyuncello/kg/internal/model"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
)

// GraphStore implements GraphStore using Neo4j.
type GraphStore struct {
	driver neo4j.DriverWithContext
	// GroupID는 에이전트별 그래프 분리를 위한 네임스페이스 식별자.
	// 빈 값은 "default"로 취급된다. 모든 Cypher 쿼리는 이 값을 기준으로
	// Entity 노드를 필터링한다. MCP 핸들러에서 일시적으로 변경 가능.
	GroupID string
}

// groupIDOrDefault는 빈 GroupID를 "default"로 정규화한다.
func (s *GraphStore) groupIDOrDefault() string {
	if s == nil || s.GroupID == "" {
		return "default"
	}
	return s.GroupID
}

// NewGraphStore connects to Neo4j, verifies connectivity, and ensures the
// schema (constraints + vector index) exists.
func NewGraphStore(uri, username, password string) (*GraphStore, error) {
	driver, err := neo4j.NewDriverWithContext(uri, neo4j.BasicAuth(username, password, ""),
		// Configure connection pool for long-running ingest scenarios.
		// LLM extraction can take 30+ min with zero Neo4j queries during that time.
		// ConnectionLivenessCheckTimeout (default: disabled/MaxInt64) must be set
		// so the pool validates idle connections before reuse — otherwise a
		// server-side closed connection causes a nil-pointer panic on next query.
		func(c *neo4j.Config) {
			c.MaxConnectionLifetime = 2 * time.Hour
			c.ConnectionLivenessCheckTimeout = 30 * time.Second
			c.MaxConnectionPoolSize = 100
			c.SocketKeepalive = true
		},
	)
	if err != nil {
		return nil, fmt.Errorf("neo4j new driver: %w", err)
	}
	// Verify connectivity
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := driver.VerifyConnectivity(ctx); err != nil {
		_ = driver.Close(context.Background())
		return nil, fmt.Errorf("neo4j verify connectivity: %w", err)
	}
	s := &GraphStore{driver: driver}
	if err := s.ensureSchema(ctx); err != nil {
		_ = driver.Close(context.Background())
		return nil, fmt.Errorf("neo4j ensure schema: %w", err)
	}
	return s, nil
}

// ensureDriver checks if the driver is nil and returns an error instead of panicking.
func (s *GraphStore) ensureDriver() error {
	if s == nil || s.driver == nil {
		return fmt.Errorf("neo4j driver is nil — store not initialized or closed")
	}
	return nil
}

// Driver returns the underlying neo4j driver (used by VectorStore to share
// the connection).
func (s *GraphStore) Driver() neo4j.DriverWithContext {
	return s.driver
}

// ensureSchema creates constraints and the vector index.
func (s *GraphStore) ensureSchema(ctx context.Context) error {
	constraints := []string{
		`CREATE CONSTRAINT entity_id IF NOT EXISTS FOR (e:Entity) REQUIRE e.id IS UNIQUE`,
		`CREATE CONSTRAINT chunk_id IF NOT EXISTS FOR (c:Chunk) REQUIRE c.chunk_id IS UNIQUE`,
		`CREATE CONSTRAINT community_id IF NOT EXISTS FOR (c:Community) REQUIRE c.id IS UNIQUE`,
		`CREATE CONSTRAINT ingest_state_key IF NOT EXISTS FOR (i:IngestState) REQUIRE (i.source, i.resource_id) IS UNIQUE`,
	}
	for _, c := range constraints {
		if _, err := neo4j.ExecuteQuery(ctx, s.driver, c, nil, neo4j.EagerResultTransformer); err != nil {
			// Some Neo4j versions don't support "IF NOT EXISTS" syntax for constraints
			// or the constraint may already exist — treat as non-fatal.
			// Vector index creation below is the critical one.
			fmt.Printf("[neo4j] constraint warning: %v\n", err)
		}
	}
	// Vector index for chunk embeddings
	vectorIdx := "CREATE VECTOR INDEX chunk_embedding IF NOT EXISTS FOR (c:Chunk) ON (c.embedding) " +
		"OPTIONS {indexConfig: {`vector.dimensions`: 1024, `vector.similarity_function`: 'cosine'}}"
	if _, err := neo4j.ExecuteQuery(ctx, s.driver, vectorIdx, nil, neo4j.EagerResultTransformer); err != nil {
		// Non-fatal: index may already exist or vector feature not enabled.
		fmt.Printf("[neo4j] vector index warning: %v\n", err)
	}

	// Full-text indexes for keyword search (Lucene-backed, returns BM25 scores)
	fulltextIndexes := []string{
		"CREATE FULLTEXT INDEX entity_fts IF NOT EXISTS FOR (e:Entity) ON EACH [e.id, e.name, e.description, e.type, e.aliases]",
		"CREATE FULLTEXT INDEX chunk_fts IF NOT EXISTS FOR (c:Chunk) ON EACH [c.content]",
	}
	for _, ft := range fulltextIndexes {
		if _, err := neo4j.ExecuteQuery(ctx, s.driver, ft, nil, neo4j.EagerResultTransformer); err != nil {
			fmt.Printf("[neo4j] fulltext index warning: %v\n", err)
		}
	}

	// 기존 Entity 노드 마이그레이션: group_id가 없으면 "default"로 설정
	// (에이전트별 그래프 분리 기능 추가 이전 데이터 호환성)
	if _, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (e:Entity) WHERE e.group_id IS NULL SET e.group_id = 'default'`,
		nil, neo4j.EagerResultTransformer); err != nil {
		fmt.Printf("[neo4j] group_id migration warning: %v\n", err)
	}

	return nil
}

// Close closes the Neo4j driver.
func (s *GraphStore) Close() error {
	if s.driver != nil {
		return s.driver.Close(context.Background())
	}
	return nil
}

// DeleteNode removes a node and all its edges by node ID.
func (s *GraphStore) DeleteNode(nodeID string) error {
	if err := s.ensureDriver(); err != nil {
		return err
	}
	ctx := context.Background()
	_, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (e:Entity {id: $id}) DETACH DELETE e`,
		map[string]any{"id": nodeID},
		neo4j.EagerResultTransformer,
	)
	return err
}

// --- helpers ---

// BatchCreateEntities creates Entity nodes in bulk using UNWIND.
// Each map must have an "id" key. Other keys are set as properties.
func (s *GraphStore) BatchCreateEntities(ctx context.Context, batch []map[string]any) error {
	if len(batch) == 0 {
		return nil
	}
	cypher := `UNWIND $batch AS row
		MERGE (e:Entity {id: row.id})
		SET e.name = CASE WHEN row.name <> '' THEN row.name ELSE e.name END,
		    e.type = row.type, e.description = row.description, e.source = row.source,
		    e.category = row.category, e.confidence = row.confidence, e.rank = row.rank,
		    e.created_by = row.created_by, e.source_uri = row.source_uri,
		    e.valid_from = row.valid_from, e.valid_to = row.valid_to,
		    e.provenance = row.provenance, e.aliases = row.aliases, e.merge_count = row.merge_count`
	_, err := neo4j.ExecuteQuery(ctx, s.driver, cypher,
		map[string]any{"batch": batch}, neo4j.EagerResultTransformer)
	return err
}

// BatchCreateRelationships creates typed relationships in bulk using UNWIND.
// Each map must have source_id, target_id, and edge properties.
// The relationship type is determined by the "relation" field, sanitized to
// a Neo4j-compatible type name and used as the actual relationship type
// (not just a property on a generic RELATES_TO edge).
func (s *GraphStore) BatchCreateRelationships(ctx context.Context, batch []map[string]any) error {
	if len(batch) == 0 {
		return nil
	}
	// Group by sanitized relation type so each type gets its own Cypher query
	// (Neo4j doesn't support parameterized relationship types in a single UNWIND)
	typeByRow := make([]string, len(batch))
	typeGroups := make(map[string][]map[string]any)
	for i, row := range batch {
		relation, _ := row["relation"].(string)
		if relation == "" {
			relation = "related_to"
		}
		rt := sanitizeRelType(relation)
		typeByRow[i] = rt
		typeGroups[rt] = append(typeGroups[rt], row)
	}

	for rt, rows := range typeGroups {
		cypher := `UNWIND $batch AS row
			MATCH (src:Entity {id: row.source_id}), (tgt:Entity {id: row.target_id})
			MERGE (src)-[r:` + rt + ` {id: row.id}]->(tgt)
			SET r.relation = row.relation, r.description = row.description, r.weight = row.weight,
			    r.source = row.source, r.category = row.category, r.confidence = row.confidence,
			    r.rank = row.rank, r.created_by = row.created_by, r.source_uri = row.source_uri,
			    r.valid_from = row.valid_from, r.valid_to = row.valid_to,
			    r.provenance = row.provenance, r.conflict_resolution = row.conflict_resolution,
			    r.competing = row.competing`
		_, err := neo4j.ExecuteQuery(ctx, s.driver, cypher,
			map[string]any{"batch": rows}, neo4j.EagerResultTransformer)
		if err != nil {
			return fmt.Errorf("neo4j batch create relationships (%s): %w", rt, err)
		}
	}
	return nil
}

// sanitizeRelType converts a relation string to a Neo4j-compatible relationship type.
// Neo4j relationship types must match [A-Za-z_][A-Za-z0-9_]*.
func sanitizeRelType(rel string) string {
	if rel == "" {
		return "RELATED_TO"
	}
	var b strings.Builder
	for i, r := range rel {
		if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r == '_' {
			b.WriteRune(r)
		} else if r >= '0' && r <= '9' {
			if i == 0 {
				b.WriteRune('_') // can't start with digit
			}
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	result := b.String()
	if result == "" {
		return "RELATED_TO"
	}
	return strings.ToUpper(result)
}

// BatchCreateChunks creates Chunk nodes with embeddings in bulk using UNWIND.
func (s *GraphStore) BatchCreateChunks(ctx context.Context, batch []map[string]any) error {
	if len(batch) == 0 {
		return nil
	}
	cypher := `UNWIND $batch AS row
		MERGE (c:Chunk {chunk_id: row.chunk_id})
		SET c.source = row.source, c.source_uri = row.source_uri, c.content = row.content,
		    c.embedding = row.embedding, c.doc_id = row.doc_id, c.chunk_index = row.chunk_index,
		    c.content_hash = row.content_hash, c.seen_token = row.seen_token,
		    c.source_node_id = row.source_node_id, c.created_at = row.created_at`
	_, err := neo4j.ExecuteQuery(ctx, s.driver, cypher,
		map[string]any{"batch": batch}, neo4j.EagerResultTransformer)
	return err
}

// aliasesToJSON marshals aliases to a JSON array string (DuckDB-compatible).
func aliasesToJSON(aliases []string) string {
	b, _ := json.Marshal(aliases)
	if len(b) == 0 {
		return "[]"
	}
	return string(b)
}

// aliasesFromJSON unmarshals a JSON array string into a slice.
func aliasesFromJSON(s string) []string {
	if s == "" || s == "[]" || s == "null" {
		return nil
	}
	var a []string
	if err := json.Unmarshal([]byte(s), &a); err != nil {
		return nil
	}
	return a
}

// nodeProps builds the property map for a node (used in MERGE/CREATE).
// group_id는 빈 값이면 "default"로 정규화한다 (DuckDB 호환성 유지).
func nodeProps(n *model.Node) map[string]any {
	gid := n.GroupID
	if gid == "" {
		gid = "default"
	}
	return map[string]any{
		"id":          n.NodeID,
		"name":        n.Name,
		"type":        n.EntityType,
		"description": n.Description,
		"source":      n.Source,
		"category":    n.Category,
		"confidence":  n.Confidence,
		"rank":        n.Rank,
		"created_by":  n.CreatedBy,
		"source_uri":  n.SourceURI,
		"valid_from":  n.ValidFrom,
		"valid_to":    n.ValidTo,
		"provenance":  n.Provenance,
		"aliases":     aliasesToJSON(n.Aliases),
		"merge_count": n.MergeCount,
		"group_id":    gid,
	}
}

// scanNodeFromRecord builds a Node from a Neo4j record map.
func scanNodeFromRecord(rec *neo4j.Record, nodeKey string) (*model.Node, error) {
	val, _, err := neo4j.GetRecordValue[neo4j.Node](rec, nodeKey)
	if err != nil {
		return nil, fmt.Errorf("get node from record: %w", err)
	}
	return nodeFromProps(val.Props), nil
}

// nodeFromProps converts a Neo4j node property map to a model.Node.
func nodeFromProps(props map[string]any) *model.Node {
	getStr := func(k string) string {
		if v, ok := props[k]; ok {
			if s, ok := v.(string); ok {
				return s
			}
		}
		return ""
	}
	getFloat := func(k string) float64 {
		if v, ok := props[k]; ok {
			switch n := v.(type) {
			case float64:
				return n
			case int64:
				return float64(n)
			case int:
				return float64(n)
			}
		}
		return 0
	}
	getInt := func(k string) int {
		if v, ok := props[k]; ok {
			switch n := v.(type) {
			case int64:
				return int(n)
			case int:
				return n
			case float64:
				return int(n)
			}
		}
		return 0
	}
	return &model.Node{
		NodeID:      getStr("id"),
		Name:        getStr("name"),
		EntityType:  getStr("type"),
		Description: getStr("description"),
		Source:      getStr("source"),
		Category:    getStr("category"),
		Confidence:  getFloat("confidence"),
		Rank:        getStr("rank"),
		CreatedBy:   getStr("created_by"),
		SourceURI:   getStr("source_uri"),
		ValidFrom:   getStr("valid_from"),
		ValidTo:     getStr("valid_to"),
		Provenance:  getStr("provenance"),
		Aliases:     aliasesFromJSON(getStr("aliases")),
		MergeCount:  getInt("merge_count"),
		GroupID:     getStr("group_id"),
	}
}

// --- GraphStore interface methods ---

// GetNode retrieves a node by id.
func (s *GraphStore) GetNode(id string) (*model.Node, error) {
	ctx := context.Background()
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (e:Entity {id: $id}) RETURN e LIMIT 1`,
		map[string]any{"id": id},
		neo4j.EagerResultTransformer,
	)
	if err != nil {
		return nil, fmt.Errorf("neo4j get node: %w", err)
	}
	if len(result.Records) == 0 {
		return nil, fmt.Errorf("node not found: %q", id)
	}
	return scanNodeFromRecord(result.Records[0], "e")
}

// GetNodeByDescription finds a node by its description (case-insensitive, partial match).
// group_id로 필터링하여 해당 에이전트 그룹의 노드만 반환한다.
func (s *GraphStore) GetNodeByDescription(desc string) (*model.Node, error) {
	ctx := context.Background()
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (e:Entity) WHERE toLower(e.description) CONTAINS toLower($desc) AND e.group_id = $group_id RETURN e LIMIT 1`,
		map[string]any{"desc": desc, "group_id": s.groupIDOrDefault()},
		neo4j.EagerResultTransformer,
	)
	if err != nil {
		return nil, fmt.Errorf("neo4j get node by description: %w", err)
	}
	if len(result.Records) == 0 {
		return nil, fmt.Errorf("node not found by description: %q", desc)
	}
	return scanNodeFromRecord(result.Records[0], "e")
}

// ResolveNodeID takes a string that may be a UUID or a description and returns
// the actual node id. Tries UUID → exact id → exact description → partial description.
// 모든 단계에서 group_id로 필터링하여 해당 에이전트 그룹의 노드만 매칭한다.
func (s *GraphStore) ResolveNodeID(input string) (string, error) {
	ctx := context.Background()
	gid := s.groupIDOrDefault()
	// Try as UUID / exact id first
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (e:Entity {id: $input}) WHERE e.group_id = $group_id RETURN e.id AS id LIMIT 1`,
		map[string]any{"input": input, "group_id": gid},
		neo4j.EagerResultTransformer,
	)
	if err == nil && len(result.Records) > 0 {
		if id, _, e := neo4j.GetRecordValue[string](result.Records[0], "id"); e == nil && id != "" {
			return id, nil
		}
	}
	// Fallback: exact description match
	result, err = neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (e:Entity) WHERE e.description = $input AND e.group_id = $group_id RETURN e.id AS id LIMIT 1`,
		map[string]any{"input": input, "group_id": gid},
		neo4j.EagerResultTransformer,
	)
	if err == nil && len(result.Records) > 0 {
		if id, _, e := neo4j.GetRecordValue[string](result.Records[0], "id"); e == nil && id != "" {
			return id, nil
		}
	}
	// Fallback: partial description match (CONTAINS)
	result, err = neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (e:Entity) WHERE toLower(e.description) CONTAINS toLower($input) AND e.group_id = $group_id RETURN e.id AS id LIMIT 1`,
		map[string]any{"input": input, "group_id": gid},
		neo4j.EagerResultTransformer,
	)
	if err == nil && len(result.Records) > 0 {
		if id, _, e := neo4j.GetRecordValue[string](result.Records[0], "id"); e == nil && id != "" {
			return id, nil
		}
	}
	return "", fmt.Errorf("node not found by id or description: %q", input)
}

// UpsertNode inserts or updates a node using MERGE. Returns (created, error).
// MERGE 시 group_id를 포함하여 에이전트별 그래프 분리를 보장한다.
func (s *GraphStore) UpsertNode(n *model.Node) (bool, error) {
	if err := s.ensureDriver(); err != nil {
		return false, err
	}
	ctx := context.Background()
	props := nodeProps(n)
	// Check existence first to report created vs updated
	checkRes, checkErr := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (e:Entity {id: $id, group_id: $group_id}) RETURN e.id AS id LIMIT 1`,
		map[string]any{"id": n.NodeID, "group_id": props["group_id"]},
		neo4j.EagerResultTransformer,
	)
	exists := false
	if checkErr == nil && checkRes != nil {
		exists = len(checkRes.Records) > 0
	}

	_, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MERGE (e:Entity {id: $id, group_id: $group_id})
		 SET e.name = CASE WHEN $name <> '' THEN $name ELSE e.name END,
		     e.type = $type, e.description = $description, e.source = $source,
		     e.category = $category, e.confidence = $confidence, e.rank = $rank,
		     e.created_by = $created_by,
		     e.source_uri = CASE WHEN $source_uri <> '' THEN $source_uri ELSE e.source_uri END,
		     e.valid_from = $valid_from, e.valid_to = $valid_to,
		     e.provenance = CASE WHEN $provenance <> '' THEN $provenance ELSE e.provenance END,
		     e.aliases = CASE WHEN $aliases <> 'null' AND $aliases <> '[]' THEN $aliases ELSE e.aliases END,
		     e.merge_count = $merge_count`,
		props,
		neo4j.EagerResultTransformer,
	)
	if err != nil {
		return false, fmt.Errorf("neo4j upsert node: %w", err)
	}
	return !exists, nil
}

// UpsertEdge inserts or updates an edge using MERGE. Source and target nodes
// must already exist.
//
// The relationship type is determined by sanitizeRelType(e.Relation) — e.g.,
// "authored_by" → AUTHORED_BY. This makes edges visible by their semantic
// type in Neo4j Browser instead of all being RELATES_TO.
//
// Temporal 기능: 같은 source+target+relation을 가진 기존 엣지가 있으면
// 기존 엣지의 valid_to를 현재 시간으로 설정(무효화)한 후 새 엣지를 생성한다.
// 이를 통해 팩트 변경 시 이전 엣지의 시간적 유효성을 추적할 수 있다.
// (Graphiti의 bi-temporal 패턴 참고)
func (s *GraphStore) UpsertEdge(e *model.Edge) (bool, error) {
	if err := s.ensureDriver(); err != nil {
		return false, err
	}
	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339)
	relType := sanitizeRelType(e.Relation)

	// Check existence — match by edge id across all relationship types
	checkRes, checkErr := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH ()-[r {id: $id}]->() RETURN r.id AS id LIMIT 1`,
		map[string]any{"id": e.EdgeID},
		neo4j.EagerResultTransformer,
	)
	exists := false
	if checkErr == nil && checkRes != nil {
		exists = len(checkRes.Records) > 0
	}

	// Temporal: 같은 source+target+relation을 가진 기존 엣지 무효화
	// (valid_to가 비어있거나 NULL인 현재 유효한 엣지만 대상)
	// relType이 이미 sanitize되었으므로 문자열 인터폴레이션이 안전하다.
	if _, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (s:Entity {id: $source_id})-[r:`+relType+`]->(t:Entity {id: $target_id})
		 WHERE r.relation = $relation AND (r.valid_to IS NULL OR r.valid_to = '')
		 SET r.valid_to = $now`,
		map[string]any{
			"source_id": e.SourceID,
			"target_id": e.TargetID,
			"relation":  e.Relation,
			"now":       now,
		},
		neo4j.EagerResultTransformer,
	); err != nil {
		// 무효화 실패는 non-fatal (새 엣지 생성은 계속 진행)
		fmt.Printf("[neo4j] temporal edge invalidation warning: %v\n", err)
	}

	// 새 엣지의 valid_from이 비어있으면 현재 시간으로 설정
	validFrom := e.ValidFrom
	if validFrom == "" {
		validFrom = now
	}

	// relType은 sanitizeRelType()에서 [A-Za-z_][A-Za-z0-9_]*만 통과하므로
	// Cypher 인젝션에 안전하다. 문자열 인터폴레이션으로 관계 타입을 지정.
	_, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (s:Entity {id: $source_id}), (t:Entity {id: $target_id})
		 MERGE (s)-[r:`+relType+` {id: $edge_id}]->(t)
		 SET r.relation = $relation, r.description = $description, r.weight = $weight,
		     r.source = $source, r.category = $category, r.confidence = $confidence,
		     r.rank = $rank, r.created_by = $created_by, r.source_uri = $source_uri,
		     r.valid_from = $valid_from, r.valid_to = $valid_to,
		     r.provenance = $provenance, r.conflict_resolution = $conflict_resolution,
		     r.competing = $competing`,
		map[string]any{
			"source_id":           e.SourceID,
			"target_id":           e.TargetID,
			"edge_id":             e.EdgeID,
			"relation":            e.Relation,
			"description":         e.Description,
			"weight":              e.Weight,
			"source":              e.Source,
			"category":            e.Category,
			"confidence":          e.Confidence,
			"rank":                e.Rank,
			"created_by":          e.CreatedBy,
			"source_uri":          e.SourceURI,
			"valid_from":          validFrom,
			"valid_to":            e.ValidTo,
			"provenance":          e.Provenance,
			"conflict_resolution": e.ConflictResolution,
			"competing":           e.Competing,
		},
		neo4j.EagerResultTransformer,
	)
	if err != nil {
		return false, fmt.Errorf("neo4j upsert edge: %w", err)
	}
	return !exists, nil
}

// InsertNode inserts a new node. Fails if duplicate.
func (s *GraphStore) InsertNode(n *model.Node) error {
	ctx := context.Background()
	props := nodeProps(n)
	_, err := neo4j.ExecuteQuery(ctx, s.driver,
		`CREATE (e:Entity {id: $id, name: $name, type: $type, description: $description, source: $source,
		   category: $category, confidence: $confidence, rank: $rank,
		   created_by: $created_by, source_uri: $source_uri,
		   valid_from: $valid_from, valid_to: $valid_to,
		   provenance: $provenance, aliases: $aliases, merge_count: $merge_count})`,
		props,
		neo4j.EagerResultTransformer,
	)
	return err
}

// InsertEdge inserts a new edge. Fails if duplicate.
// Uses sanitizeRelType(e.Relation) as the actual relationship type.
func (s *GraphStore) InsertEdge(e *model.Edge) error {
	ctx := context.Background()
	relType := sanitizeRelType(e.Relation)
	_, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (s:Entity {id: $source_id}), (t:Entity {id: $target_id})
		 CREATE (s)-[r:`+relType+` {id: $edge_id, relation: $relation, description: $description,
		   weight: $weight, source: $source, category: $category, confidence: $confidence,
		   rank: $rank, created_by: $created_by, source_uri: $source_uri,
		   valid_from: $valid_from, valid_to: $valid_to, provenance: $provenance,
		   conflict_resolution: $conflict_resolution, competing: $competing}]->(t)`,
		map[string]any{
			"source_id":           e.SourceID,
			"target_id":           e.TargetID,
			"edge_id":             e.EdgeID,
			"relation":            e.Relation,
			"description":         e.Description,
			"weight":              e.Weight,
			"source":              e.Source,
			"category":            e.Category,
			"confidence":          e.Confidence,
			"rank":                e.Rank,
			"created_by":          e.CreatedBy,
			"source_uri":          e.SourceURI,
			"valid_from":          e.ValidFrom,
			"valid_to":            e.ValidTo,
			"provenance":          e.Provenance,
			"conflict_resolution": e.ConflictResolution,
			"competing":           e.Competing,
		},
		neo4j.EagerResultTransformer,
	)
	return err
}

// BulkInsertNodes inserts multiple nodes in batches using UNWIND.
func (s *GraphStore) BulkInsertNodes(nodes []model.Node) (int, error) {
	if len(nodes) == 0 {
		return 0, nil
	}
	ctx := context.Background()
	const batchSize = 1000
	inserted := 0
	for i := 0; i < len(nodes); i += batchSize {
		end := i + batchSize
		if end > len(nodes) {
			end = len(nodes)
		}
		batch := nodes[i:end]
		data := make([]map[string]any, 0, len(batch))
		for _, n := range batch {
			data = append(data, nodeProps(&n))
		}
		_, err := neo4j.ExecuteQuery(ctx, s.driver,
			`UNWIND $rows AS row
			 MERGE (e:Entity {id: row.id})
			 SET e.name = CASE WHEN row.name <> '' THEN row.name ELSE e.name END,
			     e.type = row.type, e.description = row.description, e.source = row.source,
			     e.category = row.category, e.confidence = row.confidence, e.rank = row.rank,
			     e.created_by = row.created_by, e.source_uri = row.source_uri,
			     e.valid_from = row.valid_from, e.valid_to = row.valid_to,
			     e.provenance = row.provenance, e.aliases = row.aliases, e.merge_count = row.merge_count`,
			map[string]any{"rows": data},
			neo4j.EagerResultTransformer,
		)
		if err != nil {
			return inserted, fmt.Errorf("neo4j bulk insert nodes batch %d: %w", i, err)
		}
		inserted += len(batch)
	}
	return inserted, nil
}

// BulkInsertEdges inserts multiple edges in batches using UNWIND.
// Groups by sanitized relation type (Neo4j doesn't support parameterized
// relationship types in a single UNWIND).
func (s *GraphStore) BulkInsertEdges(edges []model.Edge) (int, error) {
	if len(edges) == 0 {
		return 0, nil
	}
	ctx := context.Background()
	const batchSize = 1000
	inserted := 0
	// Group edges by sanitized relation type
	typeGroups := make(map[string][]model.Edge)
	for _, e := range edges {
		rt := sanitizeRelType(e.Relation)
		typeGroups[rt] = append(typeGroups[rt], e)
	}
	for rt, groupEdges := range typeGroups {
		for i := 0; i < len(groupEdges); i += batchSize {
			end := i + batchSize
			if end > len(groupEdges) {
				end = len(groupEdges)
			}
			batch := groupEdges[i:end]
			data := make([]map[string]any, 0, len(batch))
			for _, e := range batch {
				data = append(data, map[string]any{
					"source_id":           e.SourceID,
					"target_id":           e.TargetID,
					"edge_id":             e.EdgeID,
					"relation":            e.Relation,
					"description":         e.Description,
					"weight":              e.Weight,
					"source":              e.Source,
					"category":            e.Category,
					"confidence":          e.Confidence,
					"rank":                e.Rank,
					"created_by":          e.CreatedBy,
					"source_uri":          e.SourceURI,
					"valid_from":          e.ValidFrom,
					"valid_to":            e.ValidTo,
					"provenance":          e.Provenance,
					"conflict_resolution": e.ConflictResolution,
					"competing":           e.Competing,
				})
			}
			_, err := neo4j.ExecuteQuery(ctx, s.driver,
				`UNWIND $rows AS row
				 MATCH (s:Entity {id: row.source_id}), (t:Entity {id: row.target_id})
				 MERGE (s)-[r:`+rt+` {id: row.edge_id}]->(t)
				 SET r.relation = row.relation, r.description = row.description, r.weight = row.weight,
				     r.source = row.source, r.category = row.category, r.confidence = row.confidence,
				     r.rank = row.rank, r.created_by = row.created_by, r.source_uri = row.source_uri,
				     r.valid_from = row.valid_from, r.valid_to = row.valid_to,
				     r.provenance = row.provenance, r.conflict_resolution = row.conflict_resolution,
				     r.competing = row.competing`,
				map[string]any{"rows": data},
				neo4j.EagerResultTransformer,
			)
			if err != nil {
				return inserted, fmt.Errorf("neo4j bulk insert edges (%s) batch %d: %w", rt, i, err)
			}
			inserted += len(batch)
		}
	}
	return inserted, nil
}

// Search1Hop performs 1-hop graph traversal from a node.
// group_id로 시작 노드를 필터링하고, temporal 필터로 현재 유효한 엣지만 반환한다.
func (s *GraphStore) Search1Hop(input string, relation string, limit int) ([]model.HopResult, error) {
	nodeID, err := s.ResolveNodeID(input)
	if err != nil {
		return nil, fmt.Errorf("search1hop: %w", err)
	}
	ctx := context.Background()
	gid := s.groupIDOrDefault()
	var cypher string
	params := map[string]any{"nodeID": nodeID, "limit": limit, "group_id": gid}
	// Temporal 필터: 현재 유효한 엣지만 (valid_to가 비어있거나 미래)
	temporalFilter := "(r.valid_to IS NULL OR r.valid_to = '' OR r.valid_to > $now)"
	params["now"] = time.Now().UTC().Format(time.RFC3339)
	if relation != "" {
		cypher = `MATCH (n:Entity {id: $nodeID, group_id: $group_id})-[r]-(m:Entity)
		          WHERE r.relation CONTAINS $relation AND ` + temporalFilter + `
		          RETURN m.id AS nodeID, m.type AS type, m.description AS description,
		                 m.source AS source, m.confidence AS confidence,
		                 r.id AS edgeID, r.source_id AS edgeSourceID, r.target_id AS edgeTargetID,
		                 r.relation AS relation, r.weight AS weight, r.description AS edgeDesc
		          LIMIT $limit`
		params["relation"] = relation
	} else {
		cypher = `MATCH (n:Entity {id: $nodeID, group_id: $group_id})-[r]-(m:Entity)
		          WHERE ` + temporalFilter + `
		          RETURN m.id AS nodeID, m.type AS type, m.description AS description,
		                 m.source AS source, m.confidence AS confidence,
		                 r.id AS edgeID, startNode(r).id AS edgeSourceID, endNode(r).id AS edgeTargetID,
		                 r.relation AS relation, r.weight AS weight, r.description AS edgeDesc
		          LIMIT $limit`
	}
	result, err := neo4j.ExecuteQuery(ctx, s.driver, cypher, params, neo4j.EagerResultTransformer)
	if err != nil {
		return nil, fmt.Errorf("neo4j search1hop: %w", err)
	}
	var results []model.HopResult
	for _, rec := range result.Records {
		r := model.HopResult{Hop: 1}
		r.NodeID, _, _ = neo4j.GetRecordValue[string](rec, "nodeID")
		r.Type, _, _ = neo4j.GetRecordValue[string](rec, "type")
		r.Description, _, _ = neo4j.GetRecordValue[string](rec, "description")
		r.Source, _, _ = neo4j.GetRecordValue[string](rec, "source")
		if v, _, e := neo4j.GetRecordValue[float64](rec, "confidence"); e == nil {
			r.Confidence = v
		}
		r.EdgeID, _, _ = neo4j.GetRecordValue[string](rec, "edgeID")
		r.EdgeSourceID, _, _ = neo4j.GetRecordValue[string](rec, "edgeSourceID")
		r.EdgeTargetID, _, _ = neo4j.GetRecordValue[string](rec, "edgeTargetID")
		r.Relation, _, _ = neo4j.GetRecordValue[string](rec, "relation")
		if v, _, e := neo4j.GetRecordValue[float64](rec, "weight"); e == nil {
			r.Weight = v
		}
		r.EdgeDesc, _, _ = neo4j.GetRecordValue[string](rec, "edgeDesc")
		results = append(results, r)
	}
	return results, nil
}

// Search2Hop performs a 2-hop graph traversal from a node.
// group_id로 시작 노드를 필터링하고, temporal 필터로 현재 유효한 엣지만 반환한다.
func (s *GraphStore) Search2Hop(input string, relation string, limit int) ([]model.HopResult, error) {
	nodeID, err := s.ResolveNodeID(input)
	if err != nil {
		return nil, fmt.Errorf("search2hop: %w", err)
	}
	ctx := context.Background()
	gid := s.groupIDOrDefault()
	params := map[string]any{"nodeID": nodeID, "limit": limit, "group_id": gid, "now": time.Now().UTC().Format(time.RFC3339)}
	// Temporal 필터: 두 홉 모두 현재 유효한 엣지만
	temporalFilter := "(r1.valid_to IS NULL OR r1.valid_to = '' OR r1.valid_to > $now) AND (r2.valid_to IS NULL OR r2.valid_to = '' OR r2.valid_to > $now)"
	var cypher string
	if relation != "" {
		cypher = `MATCH (n1:Entity {id: $nodeID, group_id: $group_id})-[r1]-(mid:Entity)-[r2]-(n3:Entity)
		          WHERE n3.id <> $nodeID AND (r1.relation CONTAINS $relation OR r2.relation CONTAINS $relation) AND ` + temporalFilter + `
		          RETURN n3.id AS nodeID, n3.type AS type, n3.description AS description,
		                 n3.source AS source, n3.confidence AS confidence,
		                 r2.id AS edgeID, startNode(r2).id AS edgeSourceID, endNode(r2).id AS edgeTargetID,
		                 r2.relation AS relation, r2.weight AS weight, r2.description AS edgeDesc,
		                 r1.relation AS hop1Relation, mid.id AS intermediateID
		          LIMIT $limit`
		params["relation"] = relation
	} else {
		cypher = `MATCH (n1:Entity {id: $nodeID, group_id: $group_id})-[r1]-(mid:Entity)-[r2]-(n3:Entity)
		          WHERE n3.id <> $nodeID AND ` + temporalFilter + `
		          RETURN n3.id AS nodeID, n3.type AS type, n3.description AS description,
		                 n3.source AS source, n3.confidence AS confidence,
		                 r2.id AS edgeID, startNode(r2).id AS edgeSourceID, endNode(r2).id AS edgeTargetID,
		                 r2.relation AS relation, r2.weight AS weight, r2.description AS edgeDesc,
		                 r1.relation AS hop1Relation, mid.id AS intermediateID
		          LIMIT $limit`
	}
	result, err := neo4j.ExecuteQuery(ctx, s.driver, cypher, params, neo4j.EagerResultTransformer)
	if err != nil {
		return nil, fmt.Errorf("neo4j search2hop: %w", err)
	}
	var results []model.HopResult
	for _, rec := range result.Records {
		r := model.HopResult{Hop: 2}
		r.NodeID, _, _ = neo4j.GetRecordValue[string](rec, "nodeID")
		r.Type, _, _ = neo4j.GetRecordValue[string](rec, "type")
		r.Description, _, _ = neo4j.GetRecordValue[string](rec, "description")
		r.Source, _, _ = neo4j.GetRecordValue[string](rec, "source")
		if v, _, e := neo4j.GetRecordValue[float64](rec, "confidence"); e == nil {
			r.Confidence = v
		}
		r.EdgeID, _, _ = neo4j.GetRecordValue[string](rec, "edgeID")
		r.EdgeSourceID, _, _ = neo4j.GetRecordValue[string](rec, "edgeSourceID")
		r.EdgeTargetID, _, _ = neo4j.GetRecordValue[string](rec, "edgeTargetID")
		r.Relation, _, _ = neo4j.GetRecordValue[string](rec, "relation")
		if v, _, e := neo4j.GetRecordValue[float64](rec, "weight"); e == nil {
			r.Weight = v
		}
		r.EdgeDesc, _, _ = neo4j.GetRecordValue[string](rec, "edgeDesc")
		r.Hop1Relation, _, _ = neo4j.GetRecordValue[string](rec, "hop1Relation")
		r.IntermediateID, _, _ = neo4j.GetRecordValue[string](rec, "intermediateID")
		results = append(results, r)
	}
	return results, nil
}

// Stats returns knowledge graph statistics.
func (s *GraphStore) Stats() (*model.GraphStats, error) {
	ctx := context.Background()
	stats := &model.GraphStats{SourceDist: make(map[string]map[string]int)}

	// Node count
	if r, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (e:Entity) RETURN count(e) AS cnt`, nil, neo4j.EagerResultTransformer); err == nil && len(r.Records) > 0 {
		if v, _, e := neo4j.GetRecordValue[int64](r.Records[0], "cnt"); e == nil {
			stats.Nodes = int(v)
		}
	}
	// Edge count
	if r, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH ()-[r]->() RETURN count(r) AS cnt`, nil, neo4j.EagerResultTransformer); err == nil && len(r.Records) > 0 {
		if v, _, e := neo4j.GetRecordValue[int64](r.Records[0], "cnt"); e == nil {
			stats.Edges = int(v)
		}
	}
	// VDB (Chunk) count
	if r, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (c:Chunk) RETURN count(c) AS cnt`, nil, neo4j.EagerResultTransformer); err == nil && len(r.Records) > 0 {
		if v, _, e := neo4j.GetRecordValue[int64](r.Records[0], "cnt"); e == nil {
			stats.VDB = int(v)
		}
	}
	// Source distribution for nodes
	if r, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (e:Entity) WHERE e.source IS NOT NULL RETURN e.source AS source, count(e) AS cnt`,
		nil, neo4j.EagerResultTransformer); err == nil {
		stats.SourceDist["nodes"] = make(map[string]int)
		for _, rec := range r.Records {
			src, _, _ := neo4j.GetRecordValue[string](rec, "source")
			if cnt, _, e := neo4j.GetRecordValue[int64](rec, "cnt"); e == nil {
				stats.SourceDist["nodes"][src] = int(cnt)
			}
		}
	}
	// Source distribution for edges
	if r, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH ()-[rel]->() WHERE rel.source IS NOT NULL RETURN rel.source AS source, count(rel) AS cnt`,
		nil, neo4j.EagerResultTransformer); err == nil {
		stats.SourceDist["edges"] = make(map[string]int)
		for _, rec := range r.Records {
			src, _, _ := neo4j.GetRecordValue[string](rec, "source")
			if cnt, _, e := neo4j.GetRecordValue[int64](rec, "cnt"); e == nil {
				stats.SourceDist["edges"][src] = int(cnt)
			}
		}
	}
	// Group ID 분포 (에이전트별 그래프 분리 통계)
	if r, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (e:Entity) WHERE e.group_id IS NOT NULL RETURN e.group_id AS group_id, count(e) AS cnt`,
		nil, neo4j.EagerResultTransformer); err == nil {
		stats.SourceDist["group_ids"] = make(map[string]int)
		for _, rec := range r.Records {
			gid, _, _ := neo4j.GetRecordValue[string](rec, "group_id")
			if cnt, _, e := neo4j.GetRecordValue[int64](rec, "cnt"); e == nil {
				stats.SourceDist["group_ids"][gid] = int(cnt)
			}
		}
	}
	return stats, nil
}

// GetWatermark returns the last-processed watermark for a source+resource pair.
func (s *GraphStore) GetWatermark(source, resourceID string) (string, error) {
	ctx := context.Background()
	result, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MATCH (i:IngestState {source: $source, resource_id: $resource_id})
		 RETURN i.watermark AS watermark LIMIT 1`,
		map[string]any{"source": source, "resource_id": resourceID},
		neo4j.EagerResultTransformer,
	)
	if err != nil {
		return "", fmt.Errorf("neo4j get watermark: %w", err)
	}
	if len(result.Records) == 0 {
		return "", nil
	}
	wm, _, _ := neo4j.GetRecordValue[string](result.Records[0], "watermark")
	return wm, nil
}

// SetWatermark updates or inserts the watermark for a source+resource pair.
func (s *GraphStore) SetWatermark(source, resourceID, watermark string) error {
	ctx := context.Background()
	_, err := neo4j.ExecuteQuery(ctx, s.driver,
		`MERGE (i:IngestState {source: $source, resource_id: $resource_id})
		 SET i.watermark = $watermark, i.updated_at = $updated_at`,
		map[string]any{
			"source":      source,
			"resource_id": resourceID,
			"watermark":   watermark,
			"updated_at":  time.Now().Unix(),
		},
		neo4j.EagerResultTransformer,
	)
	if err != nil {
		return fmt.Errorf("neo4j set watermark: %w", err)
	}
	return nil
}

// BulkUpsertNodes upserts multiple nodes in batches using UNWIND + MERGE.
// This is much faster than calling UpsertNode individually (1 query per batch
// instead of 2 queries per node). group_id is included in MERGE to match
// the single-node UpsertNode behavior.
func (s *GraphStore) BulkUpsertNodes(nodes []model.Node) (int, error) {
	if len(nodes) == 0 {
		return 0, nil
	}
	ctx := context.Background()
	const batchSize = 1000
	upserted := 0
	for i := 0; i < len(nodes); i += batchSize {
		end := i + batchSize
		if end > len(nodes) {
			end = len(nodes)
		}
		batch := nodes[i:end]
		data := make([]map[string]any, 0, len(batch))
		for _, n := range batch {
			data = append(data, nodeProps(&n))
		}
		_, err := neo4j.ExecuteQuery(ctx, s.driver,
			`UNWIND $rows AS row
			 MERGE (e:Entity {id: row.id, group_id: row.group_id})
			 SET e.name = CASE WHEN row.name <> '' THEN row.name ELSE e.name END,
			     e.type = row.type, e.description = row.description, e.source = row.source,
			     e.category = row.category, e.confidence = row.confidence, e.rank = row.rank,
			     e.created_by = row.created_by,
			     e.source_uri = CASE WHEN row.source_uri <> '' THEN row.source_uri ELSE e.source_uri END,
			     e.valid_from = row.valid_from, e.valid_to = row.valid_to,
			     e.provenance = CASE WHEN row.provenance <> '' THEN row.provenance ELSE e.provenance END,
			     e.aliases = CASE WHEN row.aliases <> 'null' AND row.aliases <> '[]' THEN row.aliases ELSE e.aliases END,
			     e.merge_count = row.merge_count`,
			map[string]any{"rows": data},
			neo4j.EagerResultTransformer,
		)
		if err != nil {
			return upserted, fmt.Errorf("neo4j bulk upsert nodes batch %d: %w", i, err)
		}
		upserted += len(batch)
	}
	return upserted, nil
}

// BulkUpsertEdges upserts multiple edges in batches using UNWIND + MERGE.
// Skips temporal invalidation for bulk mode (too expensive per-edge).
// Groups by sanitized relation type (Neo4j doesn't support parameterized
// relationship types in a single UNWIND).
func (s *GraphStore) BulkUpsertEdges(edges []model.Edge) (int, error) {
	if len(edges) == 0 {
		return 0, nil
	}
	ctx := context.Background()
	const batchSize = 1000
	upserted := 0
	// Group edges by sanitized relation type
	typeGroups := make(map[string][]model.Edge)
	for _, e := range edges {
		rt := sanitizeRelType(e.Relation)
		typeGroups[rt] = append(typeGroups[rt], e)
	}
	for rt, groupEdges := range typeGroups {
		for i := 0; i < len(groupEdges); i += batchSize {
			end := i + batchSize
			if end > len(groupEdges) {
				end = len(groupEdges)
			}
			batch := groupEdges[i:end]
			data := make([]map[string]any, 0, len(batch))
			for _, e := range batch {
				data = append(data, map[string]any{
					"source_id":           e.SourceID,
					"target_id":           e.TargetID,
					"edge_id":             e.EdgeID,
					"relation":            e.Relation,
					"description":         e.Description,
					"weight":              e.Weight,
					"source":              e.Source,
					"category":            e.Category,
					"confidence":          e.Confidence,
					"rank":                e.Rank,
					"created_by":          e.CreatedBy,
					"source_uri":          e.SourceURI,
					"valid_from":          e.ValidFrom,
					"valid_to":            e.ValidTo,
					"provenance":          e.Provenance,
					"conflict_resolution": e.ConflictResolution,
					"competing":           e.Competing,
				})
			}
			_, err := neo4j.ExecuteQuery(ctx, s.driver,
				`UNWIND $rows AS row
				 MATCH (s:Entity {id: row.source_id}), (t:Entity {id: row.target_id})
				 MERGE (s)-[r:`+rt+` {id: row.edge_id}]->(t)
				 SET r.relation = row.relation, r.description = row.description, r.weight = row.weight,
				     r.source = row.source, r.category = row.category, r.confidence = row.confidence,
				     r.rank = row.rank, r.created_by = row.created_by, r.source_uri = row.source_uri,
				     r.valid_from = row.valid_from, r.valid_to = row.valid_to,
				     r.provenance = row.provenance, r.conflict_resolution = row.conflict_resolution,
				     r.competing = row.competing`,
				map[string]any{"rows": data},
				neo4j.EagerResultTransformer,
			)
			if err != nil {
				return upserted, fmt.Errorf("neo4j bulk upsert edges (%s) batch %d: %w", rt, i, err)
			}
			upserted += len(batch)
		}
	}
	return upserted, nil
}
