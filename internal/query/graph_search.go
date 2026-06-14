package query

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// GraphSearch searches the knowledge graph by finding matching nodes
// and their 1-hop neighbors via edges.
func GraphSearch(gs store.GraphStore, query string, topK int) ([]model.SearchResult, error) {
	keywords := extractKeywords(query)
	if len(keywords) == 0 {
		return nil, nil
	}

	duckdbStore, ok := gs.(*store.DuckDBGraphStore)
	if !ok {
		return nil, fmt.Errorf("graph search requires DuckDBGraphStore")
	}

	return graphSearchDirect(duckdbStore, keywords, topK)
}

// graphSearchDirect performs graph search using direct SQL queries.
// Step 1: Find nodes matching keywords via LIKE.
// Step 2: Fetch 1-hop edges for matched nodes.
func graphSearchDirect(gs *store.DuckDBGraphStore, keywords []string, topK int) ([]model.SearchResult, error) {
	// Build WHERE clause with LIKE conditions on id, description, type, aliases
	// Note: aliases is VARCHAR[] so we cast to VARCHAR for LIKE matching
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

	// Step 1: Find matching nodes
	nodeQuery := fmt.Sprintf(`
		SELECT n.id, n.type, n.description, n.source, n.category, n.confidence
		FROM nodes n
		WHERE %s
		LIMIT %d
	`, whereClause, topK)

	rows, err := gs.QueryRows(nodeQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("graph search node query: %w", err)
	}
	defer rows.Close()

	type nodeInfo struct {
		id         string
		entityType string
		desc       string
		source     string
		category   string
		confidence float64
	}
	var matchedNodes []nodeInfo
	for rows.Next() {
		var n nodeInfo
		if err := rows.Scan(&n.id, &n.entityType, &n.desc, &n.source, &n.category, &n.confidence); err != nil {
			continue
		}
		matchedNodes = append(matchedNodes, n)
	}
	rows.Close()

	if len(matchedNodes) == 0 {
		return nil, nil
	}

	// Build result map keyed by doc_id to deduplicate
	resultMap := make(map[string]*model.SearchResult)

	// Cache node descriptions for human-readable edge labels
	nodeDescCache := make(map[string]string)

	// Add matched nodes as results (also populate cache)
	for _, n := range matchedNodes {
		r := model.SearchResult{
			DocID:   n.id,
			Content: fmt.Sprintf("[%s] %s", n.entityType, n.desc),
			Score:   n.confidence,
			Source:  "graph",
			Metadata: map[string]any{
				"node_id":  n.id,
				"type":     n.entityType,
				"category": n.category,
				"source":   n.source,
			},
		}
		resultMap[n.id] = &r
		if n.desc != "" {
			nodeDescCache[n.id] = n.desc
		}
	}

	// Step 2: 1-hop edge traversal for each matched node
	for _, n := range matchedNodes {
		edgeQuery := `
			SELECT e.id, e.source_id, e.target_id, e.relation, e.description,
				e.weight, e.category
			FROM edges e
			WHERE e.source_id = $1 OR e.target_id = $1
			LIMIT $2
		`
		edgeRows, err := gs.QueryRows(edgeQuery, n.id, topK)
		if err != nil {
			continue
		}

		for edgeRows.Next() {
			var edgeID, sourceID, targetID, relation, edgeDesc, category string
			var weight float64
			var descNull, catNull sql.NullString

			if err := edgeRows.Scan(&edgeID, &sourceID, &targetID, &relation, &descNull, &weight, &catNull); err != nil {
				continue
			}
			if descNull.Valid {
				edgeDesc = descNull.String
			}
			if catNull.Valid {
				category = catNull.String
			}

			// Determine neighbor node
			neighborID := targetID
			if neighborID == n.id {
				neighborID = sourceID
			}

			// Resolve labels from cache (lazy fetch if missing)
			resolveLabel := func(id string) string {
				if desc, ok := nodeDescCache[id]; ok && desc != "" {
					return desc
				}
				// Lazy fetch and cache
				dr, err := gs.QueryRows(`SELECT COALESCE(description, id) FROM nodes WHERE id = $1 LIMIT 1`, id)
				if err == nil {
					if dr.Next() {
						var d string
						if dr.Scan(&d) == nil && d != "" {
							nodeDescCache[id] = d
							dr.Close()
							return d
						}
					}
					dr.Close()
				}
				return id
			}

			srcLabel := resolveLabel(sourceID)
			tgtLabel := resolveLabel(targetID)

			edgeKey := "edge:" + edgeID
			if _, exists := resultMap[edgeKey]; !exists {
				r := model.SearchResult{
					DocID:   edgeKey,
					Content: fmt.Sprintf("%s —[%s]→ %s | %s", srcLabel, relation, tgtLabel, edgeDesc),
					Score:   weight,
					Source:  "graph",
					Metadata: map[string]any{
						"edge_id":     edgeID,
						"source_id":   sourceID,
						"target_id":   targetID,
						"relation":    relation,
						"category":    category,
						"neighbor_id": neighborID,
					},
				}
				resultMap[edgeKey] = &r
			}
		}
		edgeRows.Close()
	}

	// Convert to sorted slice
	results := make([]model.SearchResult, 0, len(resultMap))
	for _, r := range resultMap {
		results = append(results, *r)
	}

	// Sort by score descending (simple insertion sort for small lists)
	for i := 1; i < len(results); i++ {
		for j := i; j > 0 && results[j].Score > results[j-1].Score; j-- {
			results[j], results[j-1] = results[j-1], results[j]
		}
	}

	if len(results) > topK {
		results = results[:topK]
	}

	return results, nil
}
