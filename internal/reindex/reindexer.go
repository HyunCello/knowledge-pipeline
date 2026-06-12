package reindex

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/hyuncello/kg/internal/model"
	_ "github.com/marcboeker/go-duckdb"
)

// Ingester is the interface that each data source must implement.
type Ingester interface {
	Name() string
	Ingest(progress func(done, total int)) ([]model.Chunk, error)
}

// Reindexer orchestrates the full reindex process: ingest → chunk → embed → store.
type Reindexer struct {
	DB          *sql.DB
	EmbedClient *EmbedBatchClient
	BatchSize   int
	DryRun      bool
	Dimension   int
}

// NewReindexer creates a new Reindexer.
func NewReindexer(dbPath, apiBase, apiKey, model string, dimension, batchSize int, dryRun bool) (*Reindexer, error) {
	db, err := sql.Open("duckdb", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open duckdb %s: %w", dbPath, err)
	}
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping duckdb: %w", err)
	}

	embedClient := NewEmbedBatchClient(apiBase, apiKey, model, dimension)

	return &Reindexer{
		DB:          db,
		EmbedClient: embedClient,
		BatchSize:   batchSize,
		DryRun:      dryRun,
		Dimension:   dimension,
	}, nil
}

// Close closes the database connection.
func (r *Reindexer) Close() error {
	if r.DB != nil {
		return r.DB.Close()
	}
	return nil
}

// titleCase capitalizes the first letter of s.
func titleCase(s string) string {
	if len(s) == 0 {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// Run executes the reindex for the given ingesters.
func (r *Reindexer) Run(ingesters []Ingester) error {
	for _, ing := range ingesters {
		sourceName := ing.Name()
		label := titleCase(sourceName)

		fmt.Printf("[%s] Starting reindex...\n", label)

		// Step 1: Ingest raw data + chunk
		fmt.Printf("[%s] Reading and chunking data...\n", label)
		chunks, err := ing.Ingest(func(done, total int) {
			fmt.Printf("\r[%s] Ingesting files: %d/%d", label, done, total)
		})
		if err != nil {
			return fmt.Errorf("[%s] ingest: %w", sourceName, err)
		}
		fmt.Printf("\n[%s] Produced %d chunks\n", label, len(chunks))

		if len(chunks) == 0 {
			fmt.Printf("[%s] No chunks produced, skipping.\n", label)
			continue
		}

		if r.DryRun {
			fmt.Printf("[%s] Dry-run mode: skipping embedding & DB write.\n", label)
			// Print a sample of chunks
			limit := 5
			if len(chunks) < limit {
				limit = len(chunks)
			}
			for i := 0; i < limit; i++ {
				c := chunks[i]
				preview := c.Content
				if len([]rune(preview)) > 120 {
					preview = string([]rune(preview)[:120]) + "..."
				}
				fmt.Printf("  chunk[%d] doc=%s idx=%d len=%d: %s\n",
					i, c.DocID, c.ChunkIndex, len(c.Content), preview)
			}
			if len(chunks) > limit {
				fmt.Printf("  ... and %d more chunks\n", len(chunks)-limit)
			}
			continue
		}

		// Step 2: Truncate existing data for this source
		fmt.Printf("[%s] Clearing existing data from vdb...\n", label)
		if err := r.truncateSource(sourceName); err != nil {
			return fmt.Errorf("[%s] truncate: %w", sourceName, err)
		}

		// Step 3: Compute embeddings in batches
		fmt.Printf("[%s] Computing embeddings (batch_size=%d)...\n", label, r.BatchSize)
		texts := make([]string, len(chunks))
		for i, c := range chunks {
			texts[i] = c.Content
		}

		embeddings, err := r.EmbedClient.EmbedAll(texts, r.BatchSize, func(batchDone, totalBatches int) {
			done := batchDone * r.BatchSize
			if done > len(chunks) {
				done = len(chunks)
			}
			fmt.Printf("\r[%s] Embedding: %d/%d chunks (batch %d/%d)",
				label, done, len(chunks), batchDone, totalBatches)
		})
		if err != nil {
			return fmt.Errorf("[%s] embed: %w", sourceName, err)
		}
		fmt.Printf("\n[%s] Embeddings computed for %d chunks\n", label, len(embeddings))

		// Step 4: Insert into vdb
		fmt.Printf("[%s] Inserting into vdb...\n", label)
		now := time.Now().Unix()
		for i, c := range chunks {
			c.CreatedAt = now
			if i < len(embeddings) && len(embeddings[i]) > 0 {
				c.Embedding = embeddings[i]
			}
			if err := r.insertChunk(&c); err != nil {
				return fmt.Errorf("[%s] insert chunk %s: %w", sourceName, c.ChunkID, err)
			}
			if (i+1)%100 == 0 || i+1 == len(chunks) {
				fmt.Printf("\r[%s] Inserting: %d/%d", label, i+1, len(chunks))
			}
		}
		fmt.Printf("\n[%s] Done! %d chunks reindexed.\n", label, len(chunks))
	}

	return nil
}

// truncateSource deletes all rows in vdb with the given source.
func (r *Reindexer) truncateSource(source string) error {
	_, err := r.DB.Exec("DELETE FROM vdb WHERE source = $1", source)
	return err
}

// insertChunk inserts a single chunk into vdb.
func (r *Reindexer) insertChunk(c *model.Chunk) error {
	arrJSON, _ := json.Marshal(c.Embedding)
	_, err := r.DB.Exec(`INSERT INTO vdb (chunk_id, source_node_id, source, content, embedding, created_at, doc_id, chunk_index)
		VALUES ($1, $2, $3, $4, $5::FLOAT[`+fmt.Sprintf("%d", r.Dimension)+`], $6, $7, $8)`,
		c.ChunkID, c.SourceNodeID, c.Source, c.Content,
		string(arrJSON), c.CreatedAt, c.DocID, c.ChunkIndex)
	return err
}
