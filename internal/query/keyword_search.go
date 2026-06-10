package query

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// KeywordSearch performs keyword-based search using DuckDB LIKE.
func KeywordSearch(gs store.GraphStore, query string, topK int) ([]model.SearchResult, error) {
	duckdbStore, ok := gs.(*store.DuckDBGraphStore)
	if !ok {
		return nil, fmt.Errorf("keyword search requires DuckDBGraphStore")
	}
	return keywordSearchDirect(duckdbStore, query, topK)
}

// keywordSearchDirect searches vdb content using LIKE patterns with OR.
func keywordSearchDirect(gs *store.DuckDBGraphStore, query string, topK int) ([]model.SearchResult, error) {
	keywords := extractKeywords(query)
	if len(keywords) == 0 {
		return nil, nil
	}

	// Build LIKE conditions for vdb metadata search — use OR for broader matching
	conditions := make([]string, 0, len(keywords))
	args := make([]any, 0, len(keywords))
	for i, kw := range keywords {
		conditions = append(conditions, fmt.Sprintf("metadata::VARCHAR LIKE $%d", i+1))
		args = append(args, "%"+kw+"%")
	}
	whereClause := strings.Join(conditions, " OR ")

	querySQL := fmt.Sprintf(`
		SELECT chunk_id, source, metadata
		FROM vdb
		WHERE %s
		LIMIT %d
	`, whereClause, topK)

	rows, err := gs.QueryRows(querySQL, args...)
	if err != nil {
		return nil, fmt.Errorf("keyword search: %w", err)
	}
	defer rows.Close()

	var results []model.SearchResult
	for rows.Next() {
		var chunkID, source string
		var metadataJSON sql.NullString
		err := rows.Scan(&chunkID, &source, &metadataJSON)
		if err != nil {
			continue
		}
		metadata := map[string]any{
			"chunk_id": chunkID,
		}
		if metadataJSON.Valid {
			metadata["metadata"] = metadataJSON.String
		}
		r := model.SearchResult{
			DocID:    chunkID,
			Content:  metadataJSON.String, // Use metadata JSON as content placeholder
			Score:    1.0,
			Source:   "keyword",
			Metadata: metadata,
		}
		results = append(results, r)
	}
	return results, nil
}
