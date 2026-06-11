package store

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/hyuncello/kg/internal/model"

	_ "github.com/marcboeker/go-duckdb"
)

// DuckDBGraphStore implements GraphStore using DuckDB.
type DuckDBGraphStore struct {
	db *sql.DB
}

// NewDuckDBGraphStore opens the DuckDB database at dbPath and returns a GraphStore.
// It auto-creates the schema (nodes, edges, vdb tables) if they don't exist.
func NewDuckDBGraphStore(dbPath string) (*DuckDBGraphStore, error) {
	db, err := sql.Open("duckdb", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open duckdb %s: %w", dbPath, err)
	}
	// Verify connection
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping duckdb: %w", err)
	}
	s := &DuckDBGraphStore{db: db}
	if err := s.ensureSchema(); err != nil {
		return nil, fmt.Errorf("ensure schema: %w", err)
	}
	return s, nil
}

// ensureSchema creates tables if they don't exist.
func (s *DuckDBGraphStore) ensureSchema() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS nodes (
		id VARCHAR PRIMARY KEY,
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
		provenance JSON,
		aliases JSON,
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
		provenance JSON,
		conflict_resolution VARCHAR DEFAULT '',
		competing JSON
	)`)
	if err != nil {
		return fmt.Errorf("create edges table: %w", err)
	}
	_, err = s.db.Exec(`CREATE TABLE IF NOT EXISTS vdb (
		chunk_id VARCHAR PRIMARY KEY,
		source_node_id VARCHAR DEFAULT '',
		source VARCHAR DEFAULT '',
		content VARCHAR,
		embedding FLOAT[1024],
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
		doc_id VARCHAR DEFAULT '',
		chunk_index INTEGER DEFAULT 0
	)`)
	if err != nil {
		return fmt.Errorf("create vdb table: %w", err)
	}
	return nil
}

// jsonOrNull returns the string as-is if non-empty, or nil if empty.
// DuckDB JSON columns reject empty strings, so nil must be used for absent values.
func jsonOrNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// GetNode retrieves a node by id.
func (s *DuckDBGraphStore) GetNode(id string) (*model.Node, error) {
	query := `SELECT id, type, description, source, category, confidence, rank,
		created_by, source_uri, valid_from, valid_to, provenance::VARCHAR, aliases::VARCHAR, merge_count
		FROM nodes WHERE id = $1`
	row := s.db.QueryRow(query, id)
	n, err := scanNode(row)
	if err != nil {
		return nil, err
	}
	return n, nil
}

// InsertNode inserts a new node. Fails if duplicate.
func (s *DuckDBGraphStore) InsertNode(n *model.Node) error {
	aliasesJSON, _ := json.Marshal(n.Aliases)

	_, err := s.db.Exec(`INSERT INTO nodes (id, type, description, source, category,
		confidence, rank, created_by, source_uri, valid_from, valid_to, provenance, aliases, merge_count)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`,
		n.NodeID, n.EntityType, n.Description, n.Source, n.Category,
		n.Confidence, n.Rank, n.CreatedBy, n.SourceURI,
		n.ValidFrom, n.ValidTo, jsonOrNull(n.Provenance), string(aliasesJSON), n.MergeCount)
	return err
}

// InsertEdge inserts a new edge. Fails if duplicate.
func (s *DuckDBGraphStore) InsertEdge(e *model.Edge) error {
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

// UpsertNode inserts or updates a node. Returns true if a new row was created.
func (s *DuckDBGraphStore) UpsertNode(n *model.Node) (bool, error) {
	aliasesJSON, _ := json.Marshal(n.Aliases)

	// Try insert first
	err := s.InsertNode(n)
	if err == nil {
		return true, nil
	}
	// On conflict, update
	_, err = s.db.Exec(`UPDATE nodes SET type=$2, description=$3, source=$4, category=$5,
		confidence=$6, rank=$7, created_by=$8, source_uri=$9, valid_from=$10,
		valid_to=$11, provenance=$12, aliases=$13, merge_count=$14
		WHERE id = $1`,
		n.NodeID, n.EntityType, n.Description, n.Source, n.Category,
		n.Confidence, n.Rank, n.CreatedBy, n.SourceURI,
		n.ValidFrom, n.ValidTo, jsonOrNull(n.Provenance), string(aliasesJSON), n.MergeCount)
	if err != nil {
		return false, err
	}
	return false, nil
}

// UpsertEdge inserts or updates an edge. Returns true if a new row was created.
func (s *DuckDBGraphStore) UpsertEdge(e *model.Edge) (bool, error) {
	err := s.InsertEdge(e)
	if err == nil {
		return true, nil
	}
	_, err = s.db.Exec(`UPDATE edges SET source_id=$2, target_id=$3, relation=$4, description=$5,
		weight=$6, source=$7, category=$8, confidence=$9, rank=$10, source_uri=$11,
		created_by=$12, provenance=$13, valid_from=$14, valid_to=$15,
		conflict_resolution=$16, competing=$17
		WHERE id = $1`,
		e.EdgeID, e.SourceID, e.TargetID, e.Relation, e.Description,
		e.Weight, e.Source, e.Category, e.Confidence, e.Rank,
		e.SourceURI, e.CreatedBy, jsonOrNull(e.Provenance),
		e.ValidFrom, e.ValidTo, e.ConflictResolution, jsonOrNull(e.Competing))
	if err != nil {
		return false, err
	}
	return false, nil
}

// BulkInsertNodes inserts multiple nodes in a transaction. Returns inserted count.
func (s *DuckDBGraphStore) BulkInsertNodes(nodes []model.Node) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`INSERT INTO nodes (id, type, description, source, category,
		confidence, rank, created_by, source_uri, valid_from, valid_to, provenance, aliases, merge_count)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	inserted := 0
	for _, n := range nodes {
		aliasesJSON, _ := json.Marshal(n.Aliases)
		_, err := stmt.Exec(n.NodeID, n.EntityType, n.Description, n.Source, n.Category,
			n.Confidence, n.Rank, n.CreatedBy, n.SourceURI,
			n.ValidFrom, n.ValidTo, jsonOrNull(n.Provenance), string(aliasesJSON), n.MergeCount)
		if err == nil {
			inserted++
		}
	}
	return inserted, tx.Commit()
}

// BulkInsertEdges inserts multiple edges in a transaction. Returns inserted count.
func (s *DuckDBGraphStore) BulkInsertEdges(edges []model.Edge) (int, error) {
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
// If relation is non-empty, filters by that relation.
// Returns HopResult entries with edge + neighbor node info.
func (s *DuckDBGraphStore) Search1Hop(nodeID string, relation string, limit int) ([]model.HopResult, error) {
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

// Stats returns knowledge graph statistics.
func (s *DuckDBGraphStore) Stats() (*model.GraphStats, error) {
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
func (s *DuckDBGraphStore) QueryRows(query string, args ...any) (*sql.Rows, error) {
	return s.db.Query(query, args...)
}

// DB returns the underlying *sql.DB for advanced queries.
func (s *DuckDBGraphStore) DB() *sql.DB {
	return s.db
}

// Close closes the DuckDB connection.
func (s *DuckDBGraphStore) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

// --- helper functions ---

func scanNode(row *sql.Row) (*model.Node, error) {
	var n model.Node
	var aliasesJSON string

	err := row.Scan(
		&n.NodeID, &n.EntityType, &n.Description, &n.Source, &n.Category,
		&n.Confidence, &n.Rank, &n.CreatedBy, &n.SourceURI,
		&n.ValidFrom, &n.ValidTo, &n.Provenance, &aliasesJSON, &n.MergeCount,
	)
	if err != nil {
		return nil, err
	}
	if aliasesJSON != "" && aliasesJSON != "[]" {
		json.Unmarshal([]byte(aliasesJSON), &n.Aliases)
	}
	return &n, nil
}
