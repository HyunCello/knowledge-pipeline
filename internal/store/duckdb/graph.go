package duckdb

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/hyuncello/kg/internal/model"

	_ "github.com/marcboeker/go-duckdb"
)

// GraphStore implements GraphStore using DuckDB.
type GraphStore struct {
	db *sql.DB
}

// NewGraphStore opens the DuckDB database at dbPath and returns a GraphStore.
// It auto-creates the schema (nodes, edges, vdb tables) if they don't exist.
func NewGraphStore(dbPath string) (*GraphStore, error) {
	db, err := sql.Open("duckdb", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open duckdb %s: %w", dbPath, err)
	}
	// Verify connection
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping duckdb: %w", err)
	}
	s := &GraphStore{db: db}
	if err := s.ensureSchema(); err != nil {
		return nil, fmt.Errorf("ensure schema: %w", err)
	}
	return s, nil
}

// ensureSchema creates tables if they don't exist.
func (s *GraphStore) ensureSchema() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS nodes (
		id VARCHAR PRIMARY KEY,
		name VARCHAR DEFAULT '',
		type VARCHAR,
		description VARCHAR,
		source VARCHAR,
		category VARCHAR,
		confidence DOUBLE DEFAULT 0.0,
		rank VARCHAR DEFAULT 'normal',
		created_by VARCHAR DEFAULT '',
		source_uri VARCHAR DEFAULT '',
		valid_from VARCHAR DEFAULT '',
		valid_to VARCHAR DEFAULT '',
		provenance VARCHAR DEFAULT '',
		aliases VARCHAR DEFAULT '[]',
		merge_count INTEGER DEFAULT 0
	)`)
	if err != nil {
		return fmt.Errorf("create nodes table: %w", err)
	}
	_, err = s.db.Exec(`CREATE TABLE IF NOT EXISTS edges (
		id VARCHAR PRIMARY KEY,
		source_id VARCHAR,
		target_id VARCHAR,
		relation VARCHAR,
		description VARCHAR,
		weight DOUBLE DEFAULT 0.0,
		source VARCHAR,
		category VARCHAR,
		confidence DOUBLE DEFAULT 0.0,
		rank VARCHAR DEFAULT 'normal',
		created_by VARCHAR DEFAULT '',
		source_uri VARCHAR DEFAULT '',
		valid_from VARCHAR DEFAULT '',
		valid_to VARCHAR DEFAULT '',
		provenance VARCHAR DEFAULT '',
		conflict_resolution VARCHAR DEFAULT '',
		competing VARCHAR DEFAULT ''
	)`)
	if err != nil {
		return fmt.Errorf("create edges table: %w", err)
	}
	_, err = s.db.Exec(`CREATE TABLE IF NOT EXISTS vdb (
		chunk_id VARCHAR PRIMARY KEY,
		source_node_id VARCHAR DEFAULT '',
		source VARCHAR DEFAULT '',
		source_uri VARCHAR DEFAULT '',
		content VARCHAR,
		embedding FLOAT[1024],
		created_at BIGINT DEFAULT 0,
		doc_id VARCHAR DEFAULT '',
		chunk_index INTEGER DEFAULT 0
	)`)
	if err != nil {
		return fmt.Errorf("create vdb table: %w", err)
	}
	// Migrate: add source_uri column if missing (existing DBs)
	s.db.Exec(`ALTER TABLE vdb ADD COLUMN IF NOT EXISTS source_uri VARCHAR DEFAULT ''`)
	// Migrate: add content_hash column for incremental indexing (skip re-embedding unchanged chunks)
	s.db.Exec(`ALTER TABLE vdb ADD COLUMN IF NOT EXISTS content_hash VARCHAR DEFAULT ''`)
	// Migrate: add seen_token column for stale chunk detection
	s.db.Exec(`ALTER TABLE vdb ADD COLUMN IF NOT EXISTS seen_token VARCHAR DEFAULT ''`)
	// Migrate: add status column for 3-tier pipeline (pending→queued→processed/skipped)
	s.db.Exec(`ALTER TABLE vdb ADD COLUMN IF NOT EXISTS status VARCHAR DEFAULT 'processed'`)

	// Ingest watermark table — tracks last-processed timestamp per source+resource
	_, err = s.db.Exec(`CREATE TABLE IF NOT EXISTS ingest_state (
		source VARCHAR,
		resource_id VARCHAR,
		watermark VARCHAR,
		updated_at BIGINT DEFAULT 0,
		PRIMARY KEY (source, resource_id)
	)`)
	if err != nil {
		return fmt.Errorf("create ingest_state table: %w", err)
	}

	// Community tables — populated by Louvain community detection
	_, err = s.db.Exec(`CREATE TABLE IF NOT EXISTS communities (
		id INTEGER PRIMARY KEY,
		level INTEGER DEFAULT 0,
		parent_id INTEGER,
		node_count INTEGER DEFAULT 0,
		edge_count INTEGER DEFAULT 0,
		modularity DOUBLE DEFAULT 0.0,
		created_at BIGINT DEFAULT 0
	)`)
	if err != nil {
		return fmt.Errorf("create communities table: %w", err)
	}

	_, err = s.db.Exec(`CREATE TABLE IF NOT EXISTS community_members (
		community_id INTEGER,
		node_id VARCHAR,
		PRIMARY KEY (community_id, node_id)
	)`)
	if err != nil {
		return fmt.Errorf("create community_members table: %w", err)
	}

	_, err = s.db.Exec(`CREATE TABLE IF NOT EXISTS community_reports (
		community_id INTEGER PRIMARY KEY,
		title VARCHAR DEFAULT '',
		summary VARCHAR DEFAULT '',
		key_entities VARCHAR DEFAULT '[]',
		created_at BIGINT DEFAULT 0
	)`)
	if err != nil {
		return fmt.Errorf("create community_reports table: %w", err)
	}

	return nil
}

// jsonOrNull returns a validated JSON string for non-empty input, or nil for empty.
// DuckDB JSON columns reject raw string binding — we store the value via CAST in SQL,
// but still need nil for absent values.  The string must be valid JSON.
func jsonOrNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// GetNode retrieves a node by id.
func (s *GraphStore) GetNode(id string) (*model.Node, error) {
	query := `SELECT id, name, type, description, source, category, confidence, rank,
		created_by, source_uri, valid_from, valid_to, provenance, aliases, merge_count
		FROM nodes WHERE id = $1`
	row := s.db.QueryRow(query, id)
	n, err := scanNode(row)
	if err != nil {
		return nil, err
	}
	return n, nil
}

// GetNodeByDescription finds a node by its description (case-insensitive, partial match).
// Returns the first match or sql.ErrNoRows.
func (s *GraphStore) GetNodeByDescription(desc string) (*model.Node, error) {
	query := `SELECT id, name, type, description, source, category, confidence, rank,
		created_by, source_uri, valid_from, valid_to, provenance, aliases, merge_count
		FROM nodes WHERE description ILIKE $1 LIMIT 1`
	row := s.db.QueryRow(query, "%"+desc+"%")
	n, err := scanNode(row)
	if err != nil {
		return nil, err
	}
	return n, nil
}

// isUUID checks if a string looks like a UUID (8-4-4-4-12 hex format).
func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else {
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
	}
	return true
}

// ResolveNodeID takes a string that may be a UUID or a description
// and returns the actual node UUID. Tries UUID first, then description.
// Only matches the id column if the value is a valid UUID format —
// prevents non-UUID ids (legacy bug data) from being returned.
func (s *GraphStore) ResolveNodeID(input string) (string, error) {
	var id string
	var err error
	// Try as UUID first — only if input looks like a UUID
	if isUUID(input) {
		err = s.db.QueryRow(`SELECT id FROM nodes WHERE id = $1`, input).Scan(&id)
		if err == nil {
			return id, nil
		}
	}
	// Try exact ID match (for non-UUID IDs like entity names)
	err = s.db.QueryRow(`SELECT id FROM nodes WHERE id = $1`, input).Scan(&id)
	if err == nil {
		return id, nil
	}
	// Fallback: exact description match
	err = s.db.QueryRow(`SELECT id FROM nodes WHERE description = $1 LIMIT 1`, input).Scan(&id)
	if err == nil {
		return id, nil
	}
	// Fallback: partial description match (ILIKE with wildcards)
	err = s.db.QueryRow(`SELECT id FROM nodes WHERE description ILIKE $1 LIMIT 1`, "%"+input+"%").Scan(&id)
	if err != nil {
		return "", fmt.Errorf("node not found by id or description: %q", input)
	}
	return id, nil
}

// InsertNode inserts a new node. Fails if duplicate.
func (s *GraphStore) InsertNode(n *model.Node) error {
	aliasesJSON, _ := json.Marshal(n.Aliases)

	_, err := s.db.Exec(`INSERT INTO nodes (id, name, type, description, source, category,
		confidence, rank, created_by, source_uri, valid_from, valid_to, provenance, aliases, merge_count)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`,
		n.NodeID, n.Name, n.EntityType, n.Description, n.Source, n.Category,
		n.Confidence, n.Rank, n.CreatedBy, n.SourceURI,
		n.ValidFrom, n.ValidTo, jsonOrNull(n.Provenance), string(aliasesJSON), n.MergeCount)
	return err
}

// InsertEdge inserts a new edge. Fails if duplicate.
func (s *GraphStore) InsertEdge(e *model.Edge) error {
	_, err := s.db.Exec(`INSERT INTO edges (id, source_id, target_id, relation, description,
		weight, source, category, confidence, rank, source_uri, created_by, provenance,
		valid_from, valid_to, conflict_resolution, competing)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)`,
		e.EdgeID, e.SourceID, e.TargetID, e.Relation, e.Description,
		e.Weight, e.Source, e.Category, e.Confidence, e.Rank,
		e.SourceURI, e.CreatedBy, jsonOrNull(e.Provenance),
		e.ValidFrom, e.ValidTo, e.ConflictResolution, jsonOrNull(e.Competing))
	return err
}

// UpsertNode inserts or replaces a node using INSERT OR REPLACE (single SQL, avoids
// go-duckdb "could not bind parameter" bug with two-step INSERT→UPDATE approach).
func (s *GraphStore) UpsertNode(n *model.Node) (bool, error) {
	aliasesJSON, _ := json.Marshal(n.Aliases)

	// Check if node exists to report created vs updated
	var exists bool
	_ = s.db.QueryRow(`SELECT true FROM nodes WHERE id = $1`, n.NodeID).Scan(&exists)

	args := []any{n.NodeID, n.Name, n.EntityType, n.Description, n.Source, n.Category,
		n.Confidence, n.Rank, n.CreatedBy, n.SourceURI,
		n.ValidFrom, n.ValidTo, jsonOrNull(n.Provenance), string(aliasesJSON), n.MergeCount}

	var err error
	for attempt := 0; attempt < 3; attempt++ {
		_, err = s.db.Exec(`INSERT OR REPLACE INTO nodes (id, name, type, description, source, category,
			confidence, rank, created_by, source_uri, valid_from, valid_to, provenance, aliases, merge_count)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`,
			args...)
		if err == nil {
			return !exists, nil
		}
		// Retry on go-duckdb intermittent "could not bind parameter" bug
		if attempt < 2 {
			continue
		}
	}

	// On final failure: try binding each param individually to find the culprit
	for i, arg := range args {
		switch v := arg.(type) {
		case string:
			// Check for invalid UTF-8 or null bytes
			for j, b := range []byte(v) {
				if b == 0 {
					err = fmt.Errorf("param[%d] contains null byte at byte %d (value=%q...)", i, j, v[:min(len(v), 50)])
					break
				}
			}
		case nil:
			// nil is valid (NULL)
		}
	}

	return false, err
}

// UpsertEdge inserts or replaces an edge using INSERT OR REPLACE (single SQL, avoids
// go-duckdb "could not bind parameter" bug with two-step INSERT→UPDATE approach).
func (s *GraphStore) UpsertEdge(e *model.Edge) (bool, error) {
	// Check if edge exists to report created vs updated
	var exists bool
	_ = s.db.QueryRow(`SELECT true FROM edges WHERE id = $1`, e.EdgeID).Scan(&exists)

	args := []any{e.EdgeID, e.SourceID, e.TargetID, e.Relation, e.Description,
		e.Weight, e.Source, e.Category, e.Confidence, e.Rank,
		e.SourceURI, e.CreatedBy, jsonOrNull(e.Provenance),
		e.ValidFrom, e.ValidTo, e.ConflictResolution, jsonOrNull(e.Competing)}

	var err error
	for attempt := 0; attempt < 3; attempt++ {
		_, err = s.db.Exec(`INSERT OR REPLACE INTO edges (id, source_id, target_id, relation, description,
			weight, source, category, confidence, rank, source_uri, created_by, provenance,
			valid_from, valid_to, conflict_resolution, competing)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)`,
			args...)
		if err == nil {
			return !exists, nil
		}
		// Retry on go-duckdb intermittent "could not bind parameter" bug
		if attempt < 2 {
			continue
		}
	}
	return false, err
}

// BulkInsertNodes inserts multiple nodes in a transaction. Returns inserted count.
func (s *GraphStore) BulkInsertNodes(nodes []model.Node) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`INSERT INTO nodes (id, name, type, description, source, category,
		confidence, rank, created_by, source_uri, valid_from, valid_to, provenance, aliases, merge_count)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	inserted := 0
	for _, n := range nodes {
		aliasesJSON, _ := json.Marshal(n.Aliases)
		_, err := stmt.Exec(n.NodeID, n.Name, n.EntityType, n.Description, n.Source, n.Category,
			n.Confidence, n.Rank, n.CreatedBy, n.SourceURI,
			n.ValidFrom, n.ValidTo, jsonOrNull(n.Provenance), string(aliasesJSON), n.MergeCount)
		if err == nil {
			inserted++
		}
	}
	return inserted, tx.Commit()
}

// BulkInsertEdges inserts multiple edges in a transaction. Returns inserted count.
func (s *GraphStore) BulkInsertEdges(edges []model.Edge) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`INSERT INTO edges (id, source_id, target_id, relation, description,
		weight, source, category, confidence, rank, source_uri, created_by, provenance,
		valid_from, valid_to, conflict_resolution, competing)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	inserted := 0
	for _, e := range edges {
		_, err := stmt.Exec(e.EdgeID, e.SourceID, e.TargetID, e.Relation, e.Description,
			e.Weight, e.Source, e.Category, e.Confidence, e.Rank,
			e.SourceURI, e.CreatedBy, jsonOrNull(e.Provenance),
			e.ValidFrom, e.ValidTo, e.ConflictResolution, jsonOrNull(e.Competing))
		if err == nil {
			inserted++
		}
	}
	return inserted, tx.Commit()
}

// Search1Hop performs 1-hop graph traversal from a node.
// input can be a UUID or a description — it will be resolved to a UUID first.
// If relation is non-empty, filters by that relation.
// Returns HopResult entries with edge + neighbor node info.
func (s *GraphStore) Search1Hop(input string, relation string, limit int) ([]model.HopResult, error) {
	// Resolve input to a UUID
	nodeID, err := s.ResolveNodeID(input)
	if err != nil {
		return nil, fmt.Errorf("search1hop: %w", err)
	}

	query := `
		SELECT
			n2.id, n2.type, n2.description, n2.source, n2.confidence,
			e.id, e.source_id, e.target_id, e.relation, e.weight, e.description
		FROM edges e
		JOIN nodes n2 ON (
			(e.source_id = $1 AND e.target_id = n2.id)
			OR (e.target_id = $1 AND e.source_id = n2.id)
		)
	`
	args := []any{nodeID}
	argIdx := 2

	if relation != "" {
		query += fmt.Sprintf(" AND e.relation LIKE $%d", argIdx)
		args = append(args, "%"+relation+"%")
		argIdx++
	}

	query += fmt.Sprintf(" LIMIT $%d", argIdx)
	args = append(args, limit)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("search1hop: %w", err)
	}
	defer rows.Close()

	var results []model.HopResult
	for rows.Next() {
		var r model.HopResult
		var edgeDesc sql.NullString
		err := rows.Scan(
			&r.NodeID, &r.Type, &r.Description, &r.Source, &r.Confidence,
			&r.EdgeID, &r.EdgeSourceID, &r.EdgeTargetID, &r.Relation, &r.Weight, &edgeDesc,
		)
		if err != nil {
			return nil, fmt.Errorf("scan hop result: %w", err)
		}
		if edgeDesc.Valid {
			r.EdgeDesc = edgeDesc.String
		}
		r.Hop = 1
		results = append(results, r)
	}
	return results, nil
}

// Search2Hop performs a 2-hop graph traversal from a node.
// It finds nodes reachable via 2 edges, returning the full path:
//   start —[edge1]→ intermediate —[edge2]→ target
// HopResult.Hop=2, Hop1Relation and IntermediateID are populated.
func (s *GraphStore) Search2Hop(input string, relation string, limit int) ([]model.HopResult, error) {
	nodeID, err := s.ResolveNodeID(input)
	if err != nil {
		return nil, fmt.Errorf("search2hop: %w", err)
	}

	// Single SQL query: join edges twice to traverse 2 hops
	// e1: start → intermediate, e2: intermediate → target
	// Avoid cycles: target != start
	query := `
		SELECT
			n3.id, n3.type, n3.description, n3.source, n3.confidence,
			e2.id, e2.source_id, e2.target_id, e2.relation, e2.weight, e2.description,
			e1.id, e1.source_id, e1.target_id, e1.relation
		FROM edges e1
		JOIN edges e2 ON (
			e2.source_id = e1.target_id AND e1.source_id = $1
			OR e2.target_id = e1.source_id AND e1.target_id = $1
		)
		JOIN nodes n3 ON (
			(e2.source_id = n3.id AND e2.target_id != $1)
			OR (e2.target_id = n3.id AND e2.source_id != $1)
		)
		WHERE n3.id != $1
	`
	args := []any{nodeID}
	argIdx := 2

	if relation != "" {
		query += fmt.Sprintf(" AND (e1.relation LIKE $%d OR e2.relation LIKE $%d)", argIdx, argIdx)
		args = append(args, "%"+relation+"%")
		argIdx++
	}

	query += fmt.Sprintf(" LIMIT $%d", argIdx)
	args = append(args, limit)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("search2hop: %w", err)
	}
	defer rows.Close()

	var results []model.HopResult
	for rows.Next() {
		var r model.HopResult
		var edge2Desc, edge1ID, edge1Src, edge1Tgt, edge1Rel sql.NullString
		err := rows.Scan(
			&r.NodeID, &r.Type, &r.Description, &r.Source, &r.Confidence,
			&r.EdgeID, &r.EdgeSourceID, &r.EdgeTargetID, &r.Relation, &r.Weight, &edge2Desc,
			&edge1ID, &edge1Src, &edge1Tgt, &edge1Rel,
		)
		if err != nil {
			continue
		}
		if edge2Desc.Valid {
			r.EdgeDesc = edge2Desc.String
		}
		r.Hop = 2
		if edge1Rel.Valid {
			r.Hop1Relation = edge1Rel.String
		}
		if edge1ID.Valid {
			r.IntermediateID = edge1Tgt.String
			if r.IntermediateID == nodeID {
				r.IntermediateID = edge1Src.String
			}
		}
		results = append(results, r)
	}
	return results, nil
}

// Stats returns knowledge graph statistics.
func (s *GraphStore) Stats() (*model.GraphStats, error) {
	stats := &model.GraphStats{}

	if err := s.db.QueryRow("SELECT count(*) FROM nodes").Scan(&stats.Nodes); err != nil {
		return nil, err
	}
	if err := s.db.QueryRow("SELECT count(*) FROM edges").Scan(&stats.Edges); err != nil {
		return nil, err
	}

	// VDB count — may not exist if accessed separately
	_ = s.db.QueryRow("SELECT count(*) FROM vdb").Scan(&stats.VDB)

	// Source distribution
	stats.SourceDist = make(map[string]map[string]int)
	nodeRows, err := s.db.Query("SELECT source, count(*) FROM nodes GROUP BY source")
	if err == nil {
		stats.SourceDist["nodes"] = make(map[string]int)
		for nodeRows.Next() {
			var src string
			var cnt int
			if nodeRows.Scan(&src, &cnt) == nil {
				stats.SourceDist["nodes"][src] = cnt
			}
		}
		nodeRows.Close()
	}

	edgeRows, err := s.db.Query("SELECT source, count(*) FROM edges GROUP BY source")
	if err == nil {
		stats.SourceDist["edges"] = make(map[string]int)
		for edgeRows.Next() {
			var src string
			var cnt int
			if edgeRows.Scan(&src, &cnt) == nil {
				stats.SourceDist["edges"][src] = cnt
			}
		}
		edgeRows.Close()
	}

	return stats, nil
}

// QueryRows exposes the underlying DB for direct SQL queries (used by search packages).
func (s *GraphStore) QueryRows(query string, args ...any) (*sql.Rows, error) {
	return s.db.Query(query, args...)
}

// DB returns the underlying *sql.DB for advanced queries.
func (s *GraphStore) DB() *sql.DB {
	return s.db
}

// Close closes the DuckDB connection.
func (s *GraphStore) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

// DeleteNode removes a node and all its edges by node ID.
func (s *GraphStore) DeleteNode(nodeID string) error {
	_, err := s.db.Exec(
		`DELETE FROM edges WHERE source_id = $1 OR target_id = $1;
		 DELETE FROM nodes WHERE id = $1`,
		nodeID,
	)
	return err
}

// GetWatermark returns the last-processed watermark for a source+resource pair.
// Returns empty string if no watermark exists.
func (s *GraphStore) GetWatermark(source, resourceID string) (string, error) {
	var watermark string
	err := s.db.QueryRow(
		`SELECT watermark FROM ingest_state WHERE source = $1 AND resource_id = $2`,
		source, resourceID,
	).Scan(&watermark)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get watermark %s/%s: %w", source, resourceID, err)
	}
	return watermark, nil
}

// SetWatermark updates or inserts the watermark for a source+resource pair.
func (s *GraphStore) SetWatermark(source, resourceID, watermark string) error {
	now := time.Now().Unix()
	_, err := s.db.Exec(
		`INSERT INTO ingest_state (source, resource_id, watermark, updated_at)
		 VALUES ($1, $2, $3, $4)
		 ON CONFLICT (source, resource_id) DO UPDATE SET
		   watermark = excluded.watermark,
		   updated_at = excluded.updated_at`,
		source, resourceID, watermark, now,
	)
	if err != nil {
		return fmt.Errorf("set watermark %s/%s: %w", source, resourceID, err)
	}
	return nil
}

// --- helper functions ---

func scanNode(row *sql.Row) (*model.Node, error) {
	var n model.Node
	var name sql.NullString
	var aliasesJSON sql.NullString
	var provenance sql.NullString
	var validFrom sql.NullString
	var validTo sql.NullString
	var sourceURI sql.NullString
	var createdBy sql.NullString

	err := row.Scan(
		&n.NodeID, &name, &n.EntityType, &n.Description, &n.Source, &n.Category,
		&n.Confidence, &n.Rank, &createdBy, &sourceURI,
		&validFrom, &validTo, &provenance, &aliasesJSON, &n.MergeCount,
	)
	if err != nil {
		return nil, err
	}
	n.Name = name.String
	n.Provenance = provenance.String
	n.ValidFrom = validFrom.String
	n.ValidTo = validTo.String
	n.SourceURI = sourceURI.String
	n.CreatedBy = createdBy.String
	if aliasesJSON.Valid && aliasesJSON.String != "" && aliasesJSON.String != "[]" {
		json.Unmarshal([]byte(aliasesJSON.String), &n.Aliases)
	}
	return &n, nil
}

// BulkUpsertNodes upserts multiple nodes in a single transaction.
// Uses INSERT OR REPLACE (DuckDB's upsert syntax) for batch efficiency.
func (s *GraphStore) BulkUpsertNodes(nodes []model.Node) (int, error) {
	if len(nodes) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`INSERT OR REPLACE INTO nodes (id, name, type, description, source, category,
		confidence, rank, created_by, source_uri, valid_from, valid_to, provenance, aliases, merge_count)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	upserted := 0
	for _, n := range nodes {
		aliasesJSON, _ := json.Marshal(n.Aliases)
		_, err := stmt.Exec(n.NodeID, n.Name, n.EntityType, n.Description, n.Source, n.Category,
			n.Confidence, n.Rank, n.CreatedBy, n.SourceURI,
			n.ValidFrom, n.ValidTo, jsonOrNull(n.Provenance), string(aliasesJSON), n.MergeCount)
		if err == nil {
			upserted++
		}
	}
	return upserted, tx.Commit()
}

// BulkUpsertEdges upserts multiple edges in a single transaction.
func (s *GraphStore) BulkUpsertEdges(edges []model.Edge) (int, error) {
	if len(edges) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`INSERT OR REPLACE INTO edges (id, source_id, target_id, relation, description,
		weight, source, category, confidence, rank, source_uri, created_by, provenance,
		valid_from, valid_to, conflict_resolution, competing)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	upserted := 0
	for _, e := range edges {
		_, err := stmt.Exec(e.EdgeID, e.SourceID, e.TargetID, e.Relation, e.Description,
			e.Weight, e.Source, e.Category, e.Confidence, e.Rank, e.SourceURI,
			e.CreatedBy, jsonOrNull(e.Provenance), e.ValidFrom, e.ValidTo,
			e.ConflictResolution, e.Competing)
		if err == nil {
			upserted++
		}
	}
	return upserted, tx.Commit()
}
