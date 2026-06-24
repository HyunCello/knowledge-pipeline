package cli

import (
	"context"
	"fmt"
	"os"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/chunk"
	"github.com/hyuncello/kg/internal/ingest/notion"
	"github.com/hyuncello/kg/internal/storeinit"
)

func ingestNotion(ctx context.Context, database string, dryRun bool, limit int, dbPath string, incremental bool) error {
	// Read API key from env
	apiKey := os.Getenv("NOTION_API_KEY")
	if apiKey == "" {
		apiKey = config.ReadEnvKeyValue("NOTION_API_KEY")
	}
	if apiKey == "" {
		return fmt.Errorf("NOTION_API_KEY not set: export NOTION_API_KEY or add to ~/.hermes/.env")
	}

	// Build database list
	var dbs []string
	if database != "" {
		dbs = []string{database}
	}

	ingester := notion.NewNotionIngester(apiKey, dbs, limit, dryRun)

	// For incremental mode, open GraphStore early to enable watermark tracking
	if incremental && !dryRun {
		cfg, err := config.Load("")
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}
		effectiveDBPath := dbPath
		if effectiveDBPath == "" {
			effectiveDBPath = cfg.DBPath
		}
		gs, cleanup, err := storeinit.OpenGraphStoreOnly(cfg, effectiveDBPath)
		if err != nil {
			return fmt.Errorf("open graph store for watermark: %w", err)
		}
		defer cleanup()
		ingester.SetIncremental(gs)
	}

	fmt.Printf("Ingest source: notion\n")
	if len(dbs) > 0 {
		fmt.Printf("  database: %s\n", database)
	} else {
		fmt.Printf("  databases: schedule + review (default)\n")
	}
	fmt.Printf("  dry-run: %v\n", dryRun)
	fmt.Printf("  incremental: %v\n", incremental)
	fmt.Printf("  limit:   %d\n", limit)
	fmt.Println()

	if dryRun {
		result, err := ingester.Ingest(ctx, nil)
		if err != nil {
			return fmt.Errorf("notion ingest: %w", err)
		}
		printNotionIngestResult(result)
		return nil
	}

	pipeline, cleanup, err := NewPipeline(dbPath, chunk.NewNotionChunker())
	if err != nil {
		return err
	}
	defer cleanup()

	result, err := ingester.Ingest(ctx, pipeline)
	if err != nil {
		return fmt.Errorf("notion ingest: %w", err)
	}
	printNotionIngestResult(result)

	return nil
}

func printNotionIngestResult(r *notion.NotionIngestResult) {
	fmt.Println()
	fmt.Printf("Ingest complete:\n")
	fmt.Printf("  Schedule pages:  %d\n", r.SchedulePagesFetched)
	fmt.Printf("  Review pages:    %d\n", r.ReviewPagesFetched)
	fmt.Printf("  Nodes upserted:  %d\n", r.NodesUpserted)
	fmt.Printf("  Edges upserted:  %d\n", r.EdgesUpserted)
}
