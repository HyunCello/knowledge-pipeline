package reindex

import (
	"database/sql"
	"fmt"
	"log"
	"strings"

	"github.com/hyuncello/kg/internal/model"
)

// KGIngester reads nodes from the KG (DuckDB) and produces chunks for VDB reindex.
// This implements the Ingester interface so it fits into the existing Reindexer pipeline.
type KGIngester struct {
	DB *sql.DB
}

// NewKGIngester creates a KGIngester from the DuckDB path.
func NewKGIngester(dbPath string) (*KGIngester, error) {
	db, err := sql.Open("duckdb", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open duckdb %s: %w", dbPath, err)
	}
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping duckdb: %w", err)
	}
	return &KGIngester{DB: db}, nil
}

// Close closes the database connection.
func (k *KGIngester) Close() error {
	if k.DB != nil {
		return k.DB.Close()
	}
	return nil
}

// Name returns the source name for the reindexer.
func (k *KGIngester) Name() string {
	return "kg"
}

// Ingest reads KG nodes and their related edges, then produces chunks.
// Each node becomes a chunk with context from its connected edges.
func (k *KGIngester) Ingest(progress func(done, total int)) ([]model.Chunk, error) {
	// Count total nodes
	var total int
	if err := k.DB.QueryRow("SELECT count(*) FROM nodes").Scan(&total); err != nil {
		return nil, fmt.Errorf("count nodes: %w", err)
	}
	if total == 0 {
		return nil, nil
	}

	// Read all nodes
	rows, err := k.DB.Query(`
		SELECT id, type, description, source, source_uri
		FROM nodes
		ORDER BY source, type
	`)
	if err != nil {
		return nil, fmt.Errorf("query nodes: %w", err)
	}
	defer rows.Close()

	type nodeInfo struct {
		NodeID      string
		EntityType   string
		Description string
		Source       string
		SourceURI    string
	}

	var nodes []nodeInfo
	for rows.Next() {
		var n nodeInfo
		var desc, srcURI sql.NullString
		if err := rows.Scan(&n.NodeID, &n.EntityType, &desc, &n.Source, &srcURI); err != nil {
			return nil, fmt.Errorf("scan node: %w", err)
		}
		n.Description = desc.String
		n.SourceURI = srcURI.String
		nodes = append(nodes, n)
	}

	// Build edge context map: nodeID → list of edge descriptions
	edgeContext := make(map[string][]string)
	edgeRows, err := k.DB.Query(`
		SELECT source_id, target_id, relation, description
		FROM edges
	`)
	if err != nil {
		return nil, fmt.Errorf("query edges: %w", err)
	}
	defer edgeRows.Close()

	for edgeRows.Next() {
		var srcID, tgtID, relation string
		var desc sql.NullString
		if err := edgeRows.Scan(&srcID, &tgtID, &relation, &desc); err != nil {
			return nil, fmt.Errorf("scan edge: %w", err)
		}
		line := fmt.Sprintf("—[%s]→ %s", relation, tgtID)
		if desc.Valid && desc.String != "" {
			line = fmt.Sprintf("—[%s]→ %s (%s)", relation, tgtID, desc.String)
		}
		edgeContext[srcID] = append(edgeContext[srcID], line)
		edgeContext[tgtID] = append(edgeContext[tgtID], line)
	}

	// Produce chunks
	var chunks []model.Chunk
	for i, n := range nodes {
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("[%s] %s", n.EntityType, n.Description))
		if n.Source != "" {
			sb.WriteString(fmt.Sprintf(" (source: %s", n.Source))
			if n.SourceURI != "" {
				sb.WriteString(fmt.Sprintf(", uri: %s", n.SourceURI))
			}
			sb.WriteString(")")
		}

		if edges, ok := edgeContext[n.NodeID]; ok && len(edges) > 0 {
			sb.WriteString("\nRelations:")
			// Limit edge context to avoid huge chunks
			limit := 10
			if len(edges) < limit {
				limit = len(edges)
			}
			for j := 0; j < limit; j++ {
				sb.WriteString(fmt.Sprintf("\n  %s", edges[j]))
			}
			if len(edges) > limit {
				sb.WriteString(fmt.Sprintf("\n  ... and %d more", len(edges)-limit))
			}
		}

		chunk := model.Chunk{
			ChunkID:       fmt.Sprintf("kg-%s", n.NodeID),
			SourceNodeID:   n.NodeID,
			Source:         n.Source,
			Content:        sb.String(),
			DocID:          fmt.Sprintf("kg-%s", n.NodeID),
			ChunkIndex:     0,
		}
		chunks = append(chunks, chunk)

		if progress != nil && (i+1)%100 == 0 {
			progress(i+1, total)
		}
	}
	if progress != nil {
		progress(total, total)
	}

	log.Printf("[kg_to_vdb] Produced %d chunks from %d nodes", len(chunks), total)
	return chunks, nil
}
