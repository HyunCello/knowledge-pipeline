package cli

import (
	"context"
	"fmt"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/chunk"
	"github.com/hyuncello/kg/internal/ingest/rss"
	"github.com/hyuncello/kg/internal/storeinit"
)

func ingestRSS(ctx context.Context, feedURLs []string, opmlURL, devblogURL string, dryRun bool, limit int, dbPath string, incremental bool) error {
	// If no feeds, OPML, or devblog YAML specified, use defaults.
	if len(feedURLs) == 0 && opmlURL == "" && devblogURL == "" {
		feedURLs = []string{
			rss.DefaultGeekNewsRSS,
			rss.DefaultHackerNewsRSS,
			rss.DefaultLobstersRSS,
		}
	}

	ingester := rss.NewRSSIngester(feedURLs, limit, dryRun)
	if opmlURL != "" {
		ingester.SetOPMLURL(opmlURL)
	}
	if devblogURL != "" {
		ingester.SetDevblogYAMLURL(devblogURL)
	}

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

	fmt.Printf("Ingest source: rss\n")
	if len(feedURLs) > 0 {
		fmt.Printf("  feeds:   %d explicit\n", len(feedURLs))
	}
	if opmlURL != "" {
		fmt.Printf("  opml:    %s\n", opmlURL)
	}
	if devblogURL != "" {
		fmt.Printf("  devblog: %s\n", devblogURL)
	}
	fmt.Printf("  dry-run: %v\n", dryRun)
	fmt.Printf("  incremental: %v\n", incremental)
	fmt.Printf("  limit:   %d (per feed)\n", limit)
	fmt.Println()

	if dryRun {
		result, err := ingester.Ingest(ctx, nil)
		if err != nil {
			return fmt.Errorf("rss ingest: %w", err)
		}
		printRSSIngestResult(result)
		return nil
	}

	pipeline, cleanup, err := NewPipeline(dbPath, chunk.NewRSSChunker())
	if err != nil {
		return err
	}
	defer cleanup()

	result, err := ingester.Ingest(ctx, pipeline)
	if err != nil {
		return fmt.Errorf("rss ingest: %w", err)
	}
	printRSSIngestResult(result)

	return nil
}

func printRSSIngestResult(r *rss.RSSIngestResult) {
	fmt.Println()
	fmt.Printf("Ingest complete:\n")
	fmt.Printf("  Feeds:   %d\n", r.FeedsFetched)
	fmt.Printf("  Items:   %d\n", r.ItemsFetched)
	fmt.Printf("  Authors: %d\n", r.AuthorsFetched)
	fmt.Printf("  Nodes upserted:  %d\n", r.NodesUpserted)
	fmt.Printf("  Edges upserted:  %d\n", r.EdgesUpserted)
	fmt.Printf("  VDB chunks:      %d\n", r.VDBChunks)
	fmt.Printf("  Errors:          %d\n", r.Errors)
}
