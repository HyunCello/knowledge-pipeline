package cli

import (
	"context"
	"fmt"
	"os"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/chunk"
	"github.com/hyuncello/kg/internal/ingest/linear"
	"github.com/hyuncello/kg/internal/storeinit"
)

func ingestLinear(ctx context.Context, teamID string, dryRun bool, limit int, dbPath string, incremental bool) error {
	// Read API key from env
	apiKey := os.Getenv("LINEAR_API_KEY")
	if apiKey == "" {
		apiKey = config.ReadEnvKeyValue("LINEAR_API_KEY")
	}
	if apiKey == "" {
		return fmt.Errorf("LINEAR_API_KEY not set: export LINEAR_API_KEY or add to ~/.hermes/.env")
	}

	ingester := linear.NewLinearIngester(apiKey, teamID, limit, dryRun)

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

	fmt.Printf("Ingest source: linear\n")
	fmt.Printf("  team:    %s\n", teamID)
	fmt.Printf("  dry-run: %v\n", dryRun)
	fmt.Printf("  incremental: %v\n", incremental)
	fmt.Printf("  limit:   %d\n", limit)
	fmt.Println()

	if dryRun {
		result, err := ingester.Ingest(ctx, nil)
		if err != nil {
			return fmt.Errorf("linear ingest: %w", err)
		}
		printIngestResult(result)
		return nil
	}

	pipeline, cleanup, err := NewPipeline(dbPath, chunk.NewLinearChunker())
	if err != nil {
		return err
	}
	defer cleanup()

	result, err := ingester.Ingest(ctx, pipeline)
	if err != nil {
		return fmt.Errorf("linear ingest: %w", err)
	}
	printIngestResult(result)

	return nil
}

func printIngestResult(r *linear.IngestResult) {
	fmt.Println()
	fmt.Printf("Ingest complete:\n")
	fmt.Printf("  Team:     fetched=%v\n", r.TeamFetched)
	fmt.Printf("  Issues:   %d\n", r.IssuesFetched)
	fmt.Printf("  Projects: %d\n", r.ProjectsFetched)
	fmt.Printf("  Users:    %d\n", r.UsersFetched)
	fmt.Printf("  Nodes upserted:  %d\n", r.NodesUpserted)
	fmt.Printf("  Edges upserted:  %d\n", r.EdgesUpserted)
}
