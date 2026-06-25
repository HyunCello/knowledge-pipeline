package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/chunk"
	"github.com/hyuncello/kg/internal/ingest"
	"github.com/hyuncello/kg/internal/ingest/slack"
	"github.com/hyuncello/kg/internal/storeinit"
)

// toResolverConfig converts config.ResolverCfg to ingest.ResolverConfig.
// Returns nil if the resolver config is empty (no special cases configured).
func toResolverConfig(cfg config.ResolverCfg) *ingest.ResolverConfig {
	if len(cfg.Aliases) == 0 && len(cfg.Disambiguation) == 0 &&
		len(cfg.Blocklist) == 0 && len(cfg.TypeOverrides) == 0 &&
		len(cfg.ExtraHonorifics) == 0 && len(cfg.ExtraSurnames) == 0 &&
		len(cfg.ContextRules) == 0 &&
		cfg.FuzzyThreshold == 0 && !cfg.DisableFuzzy {
		return nil
	}
	rc := &ingest.ResolverConfig{
		Aliases:         cfg.Aliases,
		Disambiguation:  cfg.Disambiguation,
		Blocklist:       cfg.Blocklist,
		TypeOverrides:   cfg.TypeOverrides,
		ExtraHonorifics: cfg.ExtraHonorifics,
		ExtraSurnames:   cfg.ExtraSurnames,
		FuzzyThreshold:  cfg.FuzzyThreshold,
		DisableFuzzy:    cfg.DisableFuzzy,
	}
	// Convert context rules
	for _, cr := range cfg.ContextRules {
		rc.ContextRules = append(rc.ContextRules, ingest.ContextRuleConfig{
			When: ingest.ContextConditionConfig{
				Channel: cr.When.Channel,
			},
			Resolve: cr.Resolve,
		})
	}
	return rc
}

func ingestSlack(ctx context.Context, channelIDs []string, dryRun bool, limit int, dbPath string, incremental bool, fetchOnly bool, fromRaw string) error {
	// Load config for RawDir
	cfg, err := config.Load("")
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	rawStore := ingest.NewRawStore(cfg.RawDir)

	// ── Mode: from-raw ──
	if fromRaw != "" {
		fmt.Printf("Ingest source: slack (from raw: %s)\n", fromRaw)

		var rawData slack.RawData
		if fromRaw == "latest" {
			if err := rawStore.LoadSourceInto("slack", "", &rawData); err != nil {
				return fmt.Errorf("load raw slack: %w", err)
			}
		} else {
			if err := rawStore.LoadSourceInto("slack", fromRaw, &rawData); err != nil {
				return fmt.Errorf("load raw slack: %w", err)
			}
		}

		fmt.Printf("  fetched_at: %s\n", rawData.FetchedAt)
		fmt.Printf("  channels:   %d\n", len(rawData.Channels))
		totalMsgs := 0
		for _, cm := range rawData.ChannelMsgs {
			totalMsgs += len(cm.Messages)
		}
		fmt.Printf("  messages:   %d\n", totalMsgs)
		fmt.Printf("  dry-run:    %v\n", dryRun)
		fmt.Println()

		ingester := slack.NewIngester("", channelIDs, limit, dryRun)

		if dryRun {
			result, err := ingester.IngestFromRaw(ctx, nil, &rawData)
			if err != nil {
				return fmt.Errorf("slack ingest from raw: %w", err)
			}
			printSlackIngestResult(result)
			return nil
		}

		pipeline, cleanup, err := NewPipeline(dbPath, chunk.NewSlackChunker())
		if err != nil {
			return err
		}
		defer cleanup()

		// Apply resolver config from YAML
		resolverCfg := toResolverConfig(cfg.Resolver)
		if resolverCfg != nil {
			slack.SetResolverConfig(resolverCfg)
		}

		// Enable incremental mode if requested
		if incremental {
			effectiveDBPath := dbPath
			if effectiveDBPath == "" {
				effectiveDBPath = cfg.DBPath
			}
			gs, gsCleanup, err := storeinit.OpenGraphStoreOnly(cfg, effectiveDBPath)
			if err != nil {
				return fmt.Errorf("open graph store for watermark: %w", err)
			}
			defer gsCleanup()
			ingester.SetIncremental(gs)
			fmt.Printf("  incremental: %v\n", incremental)
		}

		result, err := ingester.IngestFromRaw(ctx, pipeline, &rawData)
		if err != nil {
			return fmt.Errorf("slack ingest from raw: %w", err)
		}
		printSlackIngestResult(result)
		return nil
	}

	// ── Mode: fetch-only ──
	if fetchOnly {
		apiToken := os.Getenv("SLACK_USER_TOKEN")
		if apiToken == "" {
			apiToken = config.ReadEnvKeyValue("SLACK_USER_TOKEN")
		}
		if apiToken == "" {
			return fmt.Errorf("SLACK_USER_TOKEN not set")
		}

		ingester := slack.NewIngester(apiToken, channelIDs, limit, true)
		ingester.SetRawStore(rawStore)

		fmt.Printf("Fetch-only: slack\n")
		if len(channelIDs) > 0 {
			fmt.Printf("  channels: %s\n", strings.Join(channelIDs, ", "))
		} else {
			fmt.Printf("  channels: all\n")
		}
		fmt.Printf("  limit:    %d\n", limit)
		fmt.Println()

		rawData, err := ingester.FetchOnly(ctx)
		if err != nil {
			return fmt.Errorf("slack fetch: %w", err)
		}
		fmt.Printf("\nFetch complete:\n")
		fmt.Printf("  channels:  %d\n", len(rawData.Channels))
		fmt.Printf("  users:     %d\n", len(rawData.Users))
		totalMsgs := 0
		for _, cm := range rawData.ChannelMsgs {
			totalMsgs += len(cm.Messages)
		}
		fmt.Printf("  messages:  %d\n", totalMsgs)
		return nil
	}

	// ── Mode: full (fetch + extract) ──
	apiToken := os.Getenv("SLACK_USER_TOKEN")
	if apiToken == "" {
		apiToken = config.ReadEnvKeyValue("SLACK_USER_TOKEN")
	}
	if apiToken == "" {
		return fmt.Errorf("SLACK_USER_TOKEN not set: export SLACK_USER_TOKEN or add to ~/.hermes/.env")
	}

	ingester := slack.NewIngester(apiToken, channelIDs, limit, dryRun)
	ingester.SetRawStore(rawStore)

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

	fmt.Printf("Ingest source: slack\n")
	if len(channelIDs) > 0 {
		fmt.Printf("  channels: %s\n", strings.Join(channelIDs, ", "))
	} else {
		fmt.Printf("  channels: all (default)\n")
	}
	fmt.Printf("  dry-run: %v\n", dryRun)
	fmt.Printf("  incremental: %v\n", incremental)
	fmt.Printf("  limit:   %d\n", limit)
	fmt.Println()

	if dryRun {
		result, err := ingester.Ingest(ctx, nil)
		if err != nil {
			return fmt.Errorf("slack ingest: %w", err)
		}
		printSlackIngestResult(result)
		return nil
	}

	pipeline, cleanup, err := NewPipeline(dbPath, chunk.NewSlackChunker())
	if err != nil {
		return err
	}
	defer cleanup()

	result, err := ingester.Ingest(ctx, pipeline)
	if err != nil {
		return fmt.Errorf("slack ingest: %w", err)
	}
	printSlackIngestResult(result)

	return nil
}

func printSlackIngestResult(r *slack.IngestResult) {
	fmt.Println()
	fmt.Printf("Ingest complete:\n")
	fmt.Printf("  Channels:  %d\n", r.ChannelsFetched)
	fmt.Printf("  Messages:  %d\n", r.MessagesFetched)
	fmt.Printf("  Users:     %d\n", r.UsersFetched)
	fmt.Printf("  Nodes upserted:  %d\n", r.NodesUpserted)
	fmt.Printf("  Edges upserted:  %d\n", r.EdgesUpserted)
}
