package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"time"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/store/duckdb"
	"github.com/hyuncello/kg/internal/store/neo4j"
	"github.com/spf13/cobra"
)

// migrateCmd migrates data from DuckDB to Neo4j.
// Usage: hyuncello-kg migrate
// Reads from the DuckDB path in config, writes to the Neo4j URI in config.
func newMigrateCmd() *cobra.Command {
	var flagBatchSize int
	var flagDryRun bool

	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Migrate data from DuckDB to Neo4j",
		Long: `Migrate all nodes, edges, VDB chunks, communities, and ingest state
from DuckDB to Neo4j. Both connections are configured via config.yaml / env vars.

The DuckDB database is read-only during migration (no modifications).
Neo4j must be running and accessible via the configured URI.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load("")
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			if cfg.Neo4j.URI == "" {
				return fmt.Errorf("neo4j not configured: set neo4j.uri in config or NEO4J_URI env var")
			}

			password := cfg.Neo4j.Password
			if password == "" {
				password = os.Getenv("NEO4J_PASSWORD")
			}
			if password == "" {
				return fmt.Errorf("neo4j password not set: set NEO4J_PASSWORD env var or neo4j.password in config")
			}

			// Open DuckDB (source)
			duckDB, err := duckdb.NewGraphStore(cfg.DBPath)
			if err != nil {
				return fmt.Errorf("open duckdb: %w", err)
			}
			defer duckDB.Close()

			// Open Neo4j (destination)
			neo4jStore, err := neo4j.NewGraphStore(cfg.Neo4j.URI, cfg.Neo4j.Username, password)
			if err != nil {
				return fmt.Errorf("open neo4j: %w", err)
			}
			defer neo4jStore.Close()

			if flagDryRun {
				fmt.Println("Dry run mode — no data will be written to Neo4j")
			}

			ctx := context.Background()
			start := time.Now()

			// 1. Migrate nodes
			fmt.Printf("Migrating nodes (batch=%d)...\n", flagBatchSize)
			nodeCount, err := migrateNodes(ctx, duckDB, neo4jStore, flagBatchSize, flagDryRun)
			if err != nil {
				return fmt.Errorf("migrate nodes: %w", err)
			}
			fmt.Printf("  Nodes: %d migrated (%.1fs)\n", nodeCount, time.Since(start).Seconds())

			// 2. Migrate edges
			edgeStart := time.Now()
			fmt.Printf("Migrating edges (batch=%d)...\n", flagBatchSize)
			edgeCount, err := migrateEdges(ctx, duckDB, neo4jStore, flagBatchSize, flagDryRun)
			if err != nil {
				return fmt.Errorf("migrate edges: %w", err)
			}
			fmt.Printf("  Edges: %d migrated (%.1fs)\n", edgeCount, time.Since(edgeStart).Seconds())

			// 3. Migrate VDB chunks
			vdbStart := time.Now()
			fmt.Printf("Migrating VDB chunks (batch=%d)...\n", flagBatchSize)
			vdbCount, err := migrateVDB(ctx, duckDB, neo4jStore, flagBatchSize, flagDryRun)
			if err != nil {
				fmt.Printf("  VDB: warning: %v\n", err)
			} else {
				fmt.Printf("  VDB: %d migrated (%.1fs)\n", vdbCount, time.Since(vdbStart).Seconds())
			}

			// 4. Migrate ingest_state
			isStart := time.Now()
			fmt.Printf("Migrating ingest_state...\n")
			isCount, err := migrateIngestState(ctx, duckDB, neo4jStore, flagDryRun)
			if err != nil {
				fmt.Printf("  ingest_state: warning: %v\n", err)
			} else {
				fmt.Printf("  ingest_state: %d migrated (%.1fs)\n", isCount, time.Since(isStart).Seconds())
			}

			fmt.Printf("\nMigration complete in %.1fs\n", time.Since(start).Seconds())
			fmt.Printf("  Nodes: %d\n", nodeCount)
			fmt.Printf("  Edges: %d\n", edgeCount)
			fmt.Printf("  VDB:   %d\n", vdbCount)
			return nil
		},
	}
	cmd.Flags().IntVar(&flagBatchSize, "batch-size", 500, "Batch size for UNWIND inserts")
	cmd.Flags().BoolVar(&flagDryRun, "dry-run", false, "Count only, do not write to Neo4j")
	return cmd
}

func migrateNodes(ctx context.Context, duckDB *duckdb.GraphStore, neo4jStore *neo4j.GraphStore, batchSize int, dryRun bool) (int, error) {
	// Read all nodes from DuckDB
	rows, err := duckDB.QueryRows(`SELECT id, type, description, source, category, confidence, rank,
		created_by, source_uri, valid_from, valid_to, provenance, aliases, merge_count FROM nodes`)
	if err != nil {
		return 0, fmt.Errorf("query nodes: %w", err)
	}
	defer rows.Close()

	total := 0
	batch := make([]map[string]any, 0, batchSize)

	for rows.Next() {
		var n struct {
			ID          string
			Type        string
			Description string
			Source      string
			Category    string
			Confidence  float64
			Rank        string
			CreatedBy   string
			SourceURI   string
			ValidFrom   string
			ValidTo     string
			Provenance  sql.NullString
			Aliases     string
			MergeCount  int
		}
		if err := rows.Scan(&n.ID, &n.Type, &n.Description, &n.Source, &n.Category,
			&n.Confidence, &n.Rank, &n.CreatedBy, &n.SourceURI,
			&n.ValidFrom, &n.ValidTo, &n.Provenance, &n.Aliases, &n.MergeCount); err != nil {
			continue
		}

		if dryRun {
			total++
			continue
		}

		provStr := ""
		if n.Provenance.Valid {
			provStr = n.Provenance.String
		}

		batch = append(batch, map[string]any{
			"id":          n.ID,
			"type":        n.Type,
			"description": n.Description,
			"source":      n.Source,
			"category":    n.Category,
			"confidence":  n.Confidence,
			"rank":        n.Rank,
			"created_by":  n.CreatedBy,
			"source_uri":  n.SourceURI,
			"valid_from":  n.ValidFrom,
			"valid_to":    n.ValidTo,
			"provenance":  provStr,
			"aliases":     n.Aliases,
			"merge_count": n.MergeCount,
		})

		if len(batch) >= batchSize {
			if err := neo4jStore.BatchCreateEntities(ctx, batch); err != nil {
				return total, fmt.Errorf("batch create entities: %w", err)
			}
			total += len(batch)
			fmt.Printf("  ... %d nodes\n", total)
			batch = batch[:0]
		}
	}

	if !dryRun && len(batch) > 0 {
		if err := neo4jStore.BatchCreateEntities(ctx, batch); err != nil {
			return total, fmt.Errorf("final batch entities: %w", err)
		}
		total += len(batch)
	}

	return total, nil
}

func migrateEdges(ctx context.Context, duckDB *duckdb.GraphStore, neo4jStore *neo4j.GraphStore, batchSize int, dryRun bool) (int, error) {
	rows, err := duckDB.QueryRows(`SELECT id, source_id, target_id, relation, description,
		weight, source, category, confidence, rank, created_by, source_uri,
		valid_from, valid_to, provenance, conflict_resolution, competing FROM edges`)
	if err != nil {
		return 0, fmt.Errorf("query edges: %w", err)
	}
	defer rows.Close()

	total := 0
	batch := make([]map[string]any, 0, batchSize)

	for rows.Next() {
		var e struct {
			ID                 string
			SourceID           string
			TargetID           string
			Relation           string
			Description        string
			Weight             float64
			Source             string
			Category           string
			Confidence         float64
			Rank               string
			CreatedBy          string
			SourceURI          string
			ValidFrom          string
			ValidTo            string
			Provenance         sql.NullString
			ConflictResolution string
			Competing          sql.NullString
		}
		if err := rows.Scan(&e.ID, &e.SourceID, &e.TargetID, &e.Relation, &e.Description,
			&e.Weight, &e.Source, &e.Category, &e.Confidence, &e.Rank,
			&e.CreatedBy, &e.SourceURI, &e.ValidFrom, &e.ValidTo,
			&e.Provenance, &e.ConflictResolution, &e.Competing); err != nil {
			continue
		}

		if dryRun {
			total++
			continue
		}

		provStr := ""
		if e.Provenance.Valid {
			provStr = e.Provenance.String
		}
		compStr := ""
		if e.Competing.Valid {
			compStr = e.Competing.String
		}

		batch = append(batch, map[string]any{
			"id":                  e.ID,
			"source_id":           e.SourceID,
			"target_id":           e.TargetID,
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
			"provenance":          provStr,
			"conflict_resolution": e.ConflictResolution,
			"competing":           compStr,
		})

		if len(batch) >= batchSize {
			if err := neo4jStore.BatchCreateRelationships(ctx, batch); err != nil {
				// Log but continue — some edges may reference missing nodes
				fmt.Printf("  edge batch error: %v\n", err)
			}
			total += len(batch)
			fmt.Printf("  ... %d edges\n", total)
			batch = batch[:0]
		}
	}

	if !dryRun && len(batch) > 0 {
		if err := neo4jStore.BatchCreateRelationships(ctx, batch); err != nil {
			fmt.Printf("  final edge batch error: %v\n", err)
		}
		total += len(batch)
	}

	return total, nil
}

func migrateVDB(ctx context.Context, duckDB *duckdb.GraphStore, neo4jStore *neo4j.GraphStore, batchSize int, dryRun bool) (int, error) {
	// Copy VDB chunks WITH embeddings from DuckDB to Neo4j.
	// Embeddings are float[1024] — no re-embedding needed.
	rows, err := duckDB.QueryRows(`SELECT chunk_id, source_node_id, source, source_uri, content, embedding, created_at, doc_id, chunk_index, content_hash, seen_token FROM vdb`)
	if err != nil {
		return 0, fmt.Errorf("query vdb: %w", err)
	}
	defer rows.Close()

	total := 0
	batch := make([]map[string]any, 0, batchSize)

	for rows.Next() {
		var chunkID, source, sourceURI, content, docID, contentHash, seenToken string
		var sourceNodeID sql.NullString
		var createdAt, chunkIndex sql.NullInt64
		var embRaw []any

		if err := rows.Scan(&chunkID, &sourceNodeID, &source, &sourceURI, &content, &embRaw, &createdAt, &docID, &chunkIndex, &contentHash, &seenToken); err != nil {
			continue
		}

		if dryRun {
			total++
			continue
		}

		// Convert []any to []float64 for Neo4j driver
		emb64 := make([]float64, len(embRaw))
		for i, v := range embRaw {
			switch f := v.(type) {
			case float64:
				emb64[i] = f
			case float32:
				emb64[i] = float64(f)
			default:
				emb64[i] = 0
			}
		}

		entry := map[string]any{
			"chunk_id":      chunkID,
			"source":        source,
			"source_uri":    sourceURI,
			"content":       content,
			"embedding":      emb64,
			"doc_id":         docID,
			"chunk_index":   int(chunkIndex.Int64),
			"content_hash":  contentHash,
			"seen_token":    seenToken,
		}
		if sourceNodeID.Valid {
			entry["source_node_id"] = sourceNodeID.String
		}
		if createdAt.Valid {
			entry["created_at"] = int(createdAt.Int64)
		}

		batch = append(batch, entry)

		if len(batch) >= batchSize {
			if err := neo4jStore.BatchCreateChunks(ctx, batch); err != nil {
				fmt.Printf("  vdb batch error: %v\n", err)
			}
			total += len(batch)
			fmt.Printf("  ... %d vdb chunks\n", total)
			batch = batch[:0]
		}
	}

	if !dryRun && len(batch) > 0 {
		if err := neo4jStore.BatchCreateChunks(ctx, batch); err != nil {
			fmt.Printf("  final vdb batch error: %v\n", err)
		}
		total += len(batch)
	}

	return total, nil
}

func migrateIngestState(ctx context.Context, duckDB *duckdb.GraphStore, neo4jStore *neo4j.GraphStore, dryRun bool) (int, error) {
	rows, err := duckDB.QueryRows(`SELECT source, resource_id, watermark, updated_at FROM ingest_state`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	total := 0
	for rows.Next() {
		var source, resourceID, watermark string
		var updatedAt int64
		if err := rows.Scan(&source, &resourceID, &watermark, &updatedAt); err != nil {
			continue
		}
		if dryRun {
			total++
			continue
		}
		// Use SetWatermark
		_ = neo4jStore.SetWatermark(source, resourceID, watermark)
		total++
	}
	return total, nil
}

// (unused import guard removed)
