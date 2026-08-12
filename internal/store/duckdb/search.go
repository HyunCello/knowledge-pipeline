package duckdb

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// Compile-time assertions that GraphStore implements store.SearchStore.
var _ store.SearchStore = (*GraphStore)(nil)

// --- For graph_search.go ---

// SearchNodesByKeywords finds nodes whose id, description, type, or aliases
// contain any of the given keywords (case-insensitive LIKE).
func (s *GraphStore) SearchNodesByKeywords(keywords []string, topK int) ([]store.NodeMatch, error) {
	if len(keywords) == 0 {
		return nil, nil
	}
	conditions := make([]string, 0, len(keywords))
	args := make([]any, 0, len(keywords))
	for i, kw := range keywords {
		conditions = append(conditions, fmt.Sprintf(
			"(n.id LIKE $%d OR n.description LIKE $%d OR n.type LIKE $%d OR n.aliases::VARCHAR LIKE $%d)",
			i*4+1, i*4+2, i*4+3, i*4+4,
		))
		args = append(args, "%"+kw+"%", "%"+kw+"%", "%"+kw+"%", "%"+kw+"%")
	}
	whereClause := strings.Join(conditions, " OR ")
	query := fmt.Sprintf(`
		SELECT n.id, n.type, n.description, n.source, n.category, n.confidence
		FROM nodes n
		WHERE %s
		LIMIT %d
	`, whereClause, topK)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("search nodes by keywords: %w", err)
	}
	defer rows.Close()

	var matches []store.NodeMatch
	for rows.Next() {
		var m store.NodeMatch
		var descNull, catNull sql.NullString
		if err := rows.Scan(&m.ID, &m.Type, &descNull, &m.Source, &catNull, &m.Confidence); err != nil {
			continue
		}
		if descNull.Valid {
			m.Description = descNull.String
		}
		if catNull.Valid {
			m.Category = catNull.String
		}
		matches = append(matches, m)
	}
	return matches, nil
}

// GetNodeEdges returns up to topK edges connected to the given node.
func (s *GraphStore) GetNodeEdges(nodeID string, topK int) ([]store.EdgeMatch, error) {
	rows, err := s.db.Query(`
		SELECT e.id, e.source_id, e.target_id, e.relation, e.description,
		       e.weight, e.category, e.confidence, e.created_by
		FROM edges e
		WHERE e.source_id = $1 OR e.target_id = $1
		LIMIT $2`, nodeID, topK)
	if err != nil {
		return nil, fmt.Errorf("get node edges: %w", err)
	}
	defer rows.Close()

	var matches []store.EdgeMatch
	for rows.Next() {
		var m store.EdgeMatch
		var descNull, catNull, createdByNull sql.NullString
		var confNull sql.NullFloat64
		if err := rows.Scan(&m.EdgeID, &m.SourceID, &m.TargetID, &m.Relation, &descNull, &m.Weight, &catNull, &confNull, &createdByNull); err != nil {
			continue
		}
		if descNull.Valid {
			m.Description = descNull.String
		}
		if catNull.Valid {
			m.Category = catNull.String
		}
		if confNull.Valid {
			m.Confidence = confNull.Float64
		}
		if createdByNull.Valid {
			m.CreatedBy = createdByNull.String
		}
		matches = append(matches, m)
	}
	return matches, nil
}

// GetNodeDescByID returns the description of a node by ID, falling back to the id.
func (s *GraphStore) GetNodeDescByID(nodeID string) (string, error) {
	var desc string
	err := s.db.QueryRow(`SELECT COALESCE(description, id) FROM nodes WHERE id = $1 LIMIT 1`, nodeID).Scan(&desc)
	if err != nil {
		return nodeID, nil // fall back to id on error
	}
	if desc == "" {
		return nodeID, nil
	}
	return desc, nil
}

// SearchNodesByKeywords2Hop finds nodes matching keywords and traverses 2 hops.
func (s *GraphStore) SearchNodesByKeywords2Hop(keywords []string, topK int) ([]store.Hop2Match, error) {
	if len(keywords) == 0 {
		return nil, nil
	}
	conditions := make([]string, 0, len(keywords))
	args := make([]any, 0, len(keywords))
	for i, kw := range keywords {
		conditions = append(conditions, fmt.Sprintf(
			"(n.id LIKE $%d OR n.description LIKE $%d OR n.type LIKE $%d OR n.aliases::VARCHAR LIKE $%d)",
			i*4+1, i*4+2, i*4+3, i*4+4,
		))
		args = append(args, "%"+kw+"%", "%"+kw+"%", "%"+kw+"%", "%"+kw+"%")
	}
	whereClause := strings.Join(conditions, " OR ")

	query := fmt.Sprintf(`
		SELECT DISTINCT
			n3.id, n3.type, n3.description, n3.source, n3.confidence,
			e2.id, e2.source_id, e2.target_id, e2.relation, e2.weight,
			e1.relation AS hop1_relation,
			CASE WHEN e1.target_id = n1.id THEN e1.source_id ELSE e1.target_id END AS intermediate_id
		FROM nodes n1
		JOIN edges e1 ON (e1.source_id = n1.id OR e1.target_id = n1.id)
		JOIN edges e2 ON (e2.source_id = e1.target_id OR e2.target_id = e1.source_id)
		JOIN nodes n3 ON (
			(e2.source_id = n3.id AND e2.target_id != n1.id)
			OR (e2.target_id = n3.id AND e2.source_id != n1.id)
		)
		WHERE (%s) AND n3.id != n1.id
		LIMIT $%d
	`, whereClause, len(args)+1)
	args = append(args, topK)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("search nodes 2-hop: %w", err)
	}
	defer rows.Close()

	var matches []store.Hop2Match
	for rows.Next() {
		var m store.Hop2Match
		if err := rows.Scan(&m.NodeID, &m.Type, &m.Description, &m.Source, &m.Confidence,
			&m.EdgeID, &m.EdgeSrc, &m.EdgeTgt, &m.Relation, &m.Weight,
			&m.Hop1Relation, &m.IntermediateID); err != nil {
			continue
		}
		matches = append(matches, m)
	}
	return matches, nil
}

// --- For keyword_search.go ---

// SearchVDBByKeywords searches the vdb content for documents matching any of
// the keywords. Returns up to topK*3 candidates with their word-count (doc_len).
func (s *GraphStore) SearchVDBByKeywords(keywords []string, topK int) ([]store.VDBMatch, error) {
	if len(keywords) == 0 {
		return nil, nil
	}
	conditions := make([]string, 0, len(keywords))
	args := make([]any, 0, len(keywords))
	for i, kw := range keywords {
		conditions = append(conditions, fmt.Sprintf("content LIKE $%d", i+1))
		args = append(args, "%"+kw+"%")
	}
	whereClause := strings.Join(conditions, " OR ")

	querySQL := fmt.Sprintf(`
		SELECT chunk_id, source, source_uri, content, doc_id,
			array_length(string_split(content, ' ')) as doc_len
		FROM vdb
		WHERE %s
		LIMIT %d
	`, whereClause, topK*3)

	rows, err := s.db.Query(querySQL, args...)
	if err != nil {
		return nil, fmt.Errorf("search vdb by keywords: %w", err)
	}
	defer rows.Close()

	var matches []store.VDBMatch
	for rows.Next() {
		var m store.VDBMatch
		var contentNull, sourceURINull, docIDNull sql.NullString
		var docLenNull sql.NullInt64
		if err := rows.Scan(&m.ChunkID, &m.Source, &sourceURINull, &contentNull, &docIDNull, &docLenNull); err != nil {
			continue
		}
		if contentNull.Valid {
			m.Content = contentNull.String
		}
		if sourceURINull.Valid {
			m.SourceURI = sourceURINull.String
		}
		if docIDNull.Valid {
			m.DocID = docIDNull.String
		}
		if docLenNull.Valid {
			m.DocLen = int(docLenNull.Int64)
		}
		if m.DocLen == 0 {
			m.DocLen = 1
		}
		matches = append(matches, m)
	}
	return matches, nil
}

// --- For community.go ---

// GetAllEdgesForGraph loads all edges for community detection.
func (s *GraphStore) GetAllEdgesForGraph() ([]store.EdgeForGraph, error) {
	rows, err := s.db.Query(`SELECT source_id, target_id, weight FROM edges`)
	if err != nil {
		return nil, fmt.Errorf("get all edges: %w", err)
	}
	defer rows.Close()

	var edges []store.EdgeForGraph
	for rows.Next() {
		var e store.EdgeForGraph
		if err := rows.Scan(&e.SourceID, &e.TargetID, &e.Weight); err != nil {
			continue
		}
		edges = append(edges, e)
	}
	return edges, nil
}

// ClearAndSaveCommunities deletes existing communities + members and saves the given set.
func (s *GraphStore) ClearAndSaveCommunities(communities []store.CommunityData) error {
	if _, err := s.db.Exec(`DELETE FROM community_members`); err != nil {
		return fmt.Errorf("clear community_members: %w", err)
	}
	if _, err := s.db.Exec(`DELETE FROM communities`); err != nil {
		return fmt.Errorf("clear communities: %w", err)
	}
	for _, c := range communities {
		_, err := s.db.Exec(
			`INSERT INTO communities (id, level, parent_id, node_count, edge_count, modularity, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			c.ID, c.Level, c.ParentID, c.NodeCount, c.EdgeCount, c.Modularity, 0,
		)
		if err != nil {
			return fmt.Errorf("insert community %d: %w", c.ID, err)
		}
		for _, nodeID := range c.Nodes {
			_, err := s.db.Exec(
				`INSERT INTO community_members (community_id, node_id) VALUES ($1, $2)`,
				c.ID, nodeID,
			)
			if err != nil {
				return fmt.Errorf("insert member %s→%d: %w", nodeID, c.ID, err)
			}
		}
	}
	return nil
}

// GetCommunityMembers returns the node IDs that belong to a community.
func (s *GraphStore) GetCommunityMembers(communityID int) ([]string, error) {
	rows, err := s.db.Query(`SELECT node_id FROM community_members WHERE community_id = $1 ORDER BY node_id`, communityID)
	if err != nil {
		return nil, fmt.Errorf("get community members: %w", err)
	}
	defer rows.Close()

	var members []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			members = append(members, id)
		}
	}
	return members, nil
}

// ListAllCommunities returns all communities (without member lists).
func (s *GraphStore) ListAllCommunities() ([]store.CommunityData, error) {
	rows, err := s.db.Query(`SELECT id, level, parent_id, node_count, edge_count, modularity FROM communities ORDER BY node_count DESC`)
	if err != nil {
		return nil, fmt.Errorf("list communities: %w", err)
	}
	defer rows.Close()

	var communities []store.CommunityData
	for rows.Next() {
		var c store.CommunityData
		var parentID int
		if err := rows.Scan(&c.ID, &c.Level, &parentID, &c.NodeCount, &c.EdgeCount, &c.Modularity); err == nil {
			c.ParentID = parentID
			communities = append(communities, c)
		}
	}
	return communities, nil
}

// SearchCommunitiesByKeywords finds communities containing nodes that match the keywords.
func (s *GraphStore) SearchCommunitiesByKeywords(keywords []string, topK int) ([]store.CommunityMatch, error) {
	if len(keywords) == 0 {
		return nil, nil
	}
	conditions := make([]string, 0, len(keywords))
	args := make([]any, 0, len(keywords))
	for i, kw := range keywords {
		conditions = append(conditions, fmt.Sprintf(
			"(n.id LIKE $%d OR n.description LIKE $%d OR n.type LIKE $%d)",
			i*3+1, i*3+2, i*3+3,
		))
		args = append(args, "%"+kw+"%", "%"+kw+"%", "%"+kw+"%")
	}
	whereClause := joinOrDuck(conditions)

	query := fmt.Sprintf(`
		SELECT DISTINCT cm.community_id, c.node_count, c.edge_count, c.modularity
		FROM community_members cm
		JOIN nodes n ON cm.node_id = n.id
		JOIN communities c ON cm.community_id = c.id
		WHERE %s
		ORDER BY c.node_count DESC
		LIMIT $%d
	`, whereClause, len(args)+1)
	args = append(args, topK)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("community search: %w", err)
	}
	defer rows.Close()

	var matches []store.CommunityMatch
	for rows.Next() {
		var m store.CommunityMatch
		if err := rows.Scan(&m.CommunityID, &m.NodeCount, &m.EdgeCount, &m.Modularity); err != nil {
			continue
		}
		// Fetch members
		m.Members, _ = s.GetCommunityMembers(m.CommunityID)
		// Fetch report title/summary
		s.db.QueryRow(
			`SELECT COALESCE(title, ''), COALESCE(summary, '') FROM community_reports WHERE community_id = $1`,
			m.CommunityID,
		).Scan(&m.Title, &m.Summary)
		matches = append(matches, m)
	}
	return matches, nil
}

// --- For community_report.go ---

// ClearAndSaveCommunityReports replaces all community reports with the given set.
func (s *GraphStore) ClearAndSaveCommunityReports(reports []store.CommunityReportData) error {
	if _, err := s.db.Exec(`DELETE FROM community_reports`); err != nil {
		return fmt.Errorf("delete community reports: %w", err)
	}
	for _, r := range reports {
		_, err := s.db.Exec(
			`INSERT OR REPLACE INTO community_reports (community_id, title, summary, key_entities, created_at)
			 VALUES ($1, $2, $3, $4, $5)`,
			r.CommunityID, r.Title, r.Summary, r.KeyEntities, 0,
		)
		if err != nil {
			return fmt.Errorf("upsert community report %d: %w", r.CommunityID, err)
		}
	}
	return nil
}

// GetCommunityReportTitleSummary returns the title and summary for a community.
func (s *GraphStore) GetCommunityReportTitleSummary(communityID int) (string, string, error) {
	var title, summary string
	err := s.db.QueryRow(
		`SELECT COALESCE(title, ''), COALESCE(summary, '') FROM community_reports WHERE community_id = $1`,
		communityID,
	).Scan(&title, &summary)
	if err == sql.ErrNoRows {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	return title, summary, nil
}

// --- For temporal_search.go ---

// SearchNodesByTimeRange finds nodes whose valid_from/valid_to overlap with
// the given [start, end] range. Uses DuckDB SQL range filtering.
func (s *GraphStore) SearchNodesByTimeRange(start, end string, topK int) ([]store.NodeMatch, error) {
	if start == "" || end == "" {
		return nil, nil
	}
	rows, err := s.db.Query(`
		SELECT n.id, n.type, n.description, n.source, n.category, n.confidence, n.valid_from
		FROM nodes n
		WHERE n.valid_from IS NOT NULL AND n.valid_from <> ''
		      AND n.valid_from <= $1
		      AND (n.valid_to IS NULL OR n.valid_to = '' OR n.valid_to >= $2)
		ORDER BY
		  CASE
		    WHEN n.valid_to IS NULL OR n.valid_to = '' THEN abs(date_diff('day', date($3), date(substring(n.valid_from, 1, 10))))
		    ELSE abs(date_diff('day', date($3), date(substring(n.valid_from, 1, 10))))
		  END ASC
		LIMIT $4`,
		end, start, start, topK)
	if err != nil {
		return nil, fmt.Errorf("duckdb temporal search: %w", err)
	}
	defer rows.Close()

	// Parse query midpoint for proximity scoring
	queryMid, err := parseDateSafe(start)
	if err != nil {
		queryMid = time.Now().UTC()
	}

	var matches []store.NodeMatch
	for rows.Next() {
		var m store.NodeMatch
		var validFrom sql.NullString
		if err := rows.Scan(&m.ID, &m.Type, &m.Description, &m.Source, &m.Category, &m.Confidence, &validFrom); err != nil {
			continue
		}
		// Score: inverse temporal proximity
		if validFrom.Valid && validFrom.String != "" {
			// Handle both "YYYY-MM-DD" and "YYYY-MM-DDTHH:MM:SS.###Z" formats
			datePart := validFrom.String
			if len(datePart) > 10 {
				datePart = datePart[:10]
			}
			nodeDate, err := parseDateSafe(datePart)
			if err == nil {
				daysDiff := queryMid.Sub(nodeDate).Hours() / 24
				if daysDiff < 0 {
					daysDiff = -daysDiff
				}
				m.Score = 1.0 / (1.0 + daysDiff/180.0)
			}
		}
		matches = append(matches, m)
	}
	return matches, nil
}

// parseDateSafe parses a date string in YYYY-MM-DD format.
func parseDateSafe(s string) (time.Time, error) {
	return time.Parse("2006-01-02", s)
}

// --- For consolidate.go ---

// FindNodesByName finds nodes matching the given name (exact id, name, or alias).
func (s *GraphStore) FindNodesByName(name string, topK int) ([]store.NodeMatch, error) {
	if name == "" {
		return nil, nil
	}
	rows, err := s.db.Query(`
		SELECT n.id, n.type, n.description, n.source, n.category, n.confidence
		FROM nodes n
		WHERE n.id = $1 OR n.name = $1 OR $1 = ANY(n.aliases)
		LIMIT $2`,
		name, topK)
	if err != nil {
		return nil, fmt.Errorf("duckdb find nodes by name: %w", err)
	}
	defer rows.Close()
	var matches []store.NodeMatch
	for rows.Next() {
		var m store.NodeMatch
		if err := rows.Scan(&m.ID, &m.Type, &m.Description, &m.Source, &m.Category, &m.Confidence); err != nil {
			continue
		}
		matches = append(matches, m)
	}
	return matches, nil
}

// UpdateNodeDescription updates the description of a node by ID.
func (s *GraphStore) UpdateNodeDescription(nodeID, description string) error {
	_, err := s.db.Exec(`UPDATE nodes SET description = $1 WHERE id = $2`, description, nodeID)
	if err != nil {
		return fmt.Errorf("duckdb update node description: %w", err)
	}
	return nil
}

// SetNodeConflictResolution sets the conflict_resolution and adjusts confidence.
func (s *GraphStore) SetNodeConflictResolution(nodeID, conflictResolution string, newConfidence float64) error {
	_, err := s.db.Exec(`UPDATE nodes SET conflict_resolution = $1, confidence = $2 WHERE id = $3`,
		conflictResolution, newConfidence, nodeID)
	if err != nil {
		return fmt.Errorf("duckdb set conflict resolution: %w", err)
	}
	return nil
}

// --- For epistemic labels (P3) ---

// SetEpistemicLabel is a no-op for DuckDB (no label concept).
// Epistemic classification is stored in the created_by field instead.
func (s *GraphStore) SetEpistemicLabel(nodeID, label string) error {
	return nil // DuckDB has no label concept — created_by field serves this role
}

// joinOrDuck joins conditions with OR (helper for DuckDB search).
func joinOrDuck(conditions []string) string {
	if len(conditions) == 0 {
		return "1=1"
	}
	return strings.Join(conditions, " OR ")
}

// Ensure model import is used (for type references in doc comments).
var _ = model.SearchResult{}
