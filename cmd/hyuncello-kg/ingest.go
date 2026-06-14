package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/chunk"
	"github.com/hyuncello/kg/internal/ingest"
	"github.com/hyuncello/kg/internal/store"
	"github.com/spf13/cobra"
)

// newPipeline creates an IngestPipeline with GraphStore + VectorStore.
// Returns the pipeline, a cleanup function, or an error.
func newPipeline(dbPath string, chunker chunk.SourceChunker) (*ingest.IngestPipeline, func(), error) {
	if dbPath == "" {
		cfg, err := config.Load("")
		if err != nil {
			return nil, nil, fmt.Errorf("load config: %w", err)
		}
		dbPath = cfg.DBPath
	}

	gs, err := store.NewDuckDBGraphStore(dbPath)
	if err != nil {
		return nil, nil, fmt.Errorf("open graph store: %w", err)
	}

	vs, err := store.NewDuckDBVectorStore(dbPath, "", "", "", 0)
	if err != nil {
		gs.Close()
		return nil, nil, fmt.Errorf("open vector store: %w", err)
	}

	pipeline := ingest.NewIngestPipeline(
		gs, vs, nil, /* NER — TODO: wire up extract pipeline */
		chunker,
		ingest.DefaultPipelineConfig(),
	)

	cleanup := func() {
		vs.Close()
		gs.Close()
	}

	return pipeline, cleanup, nil
}

func newIngestCmd() *cobra.Command {
	var (
		flagIngestSrc   string
		flagTeam        string
		flagDatabase    string
		flagChannel     string
		flagDryRun      bool
		flagLimit       int
		flagDBPath      string
		flagIncremental bool
	)

	cmd := &cobra.Command{
		Use:   "ingest",
		Short: "Ingest external data into KG (Linear, Notion, Slack)",
		RunE: func(cmd *cobra.Command, args []string) error {
			source := flagIngestSrc
			if source == "" {
				source = "linear"
			}

			switch source {
			case "linear":
				return ingestLinear(cmd.Context(), flagTeam, flagDryRun, flagLimit, flagDBPath, flagIncremental)
			case "notion":
				return ingestNotion(cmd.Context(), flagDatabase, flagDryRun, flagLimit, flagDBPath, flagIncremental)
			case "slack":
				channelIDs := parseCommaList(flagChannel)
				return ingestSlack(cmd.Context(), channelIDs, flagDryRun, flagLimit, flagDBPath, flagIncremental)
			default:
				return fmt.Errorf("source %q not yet implemented", source)
			}
		},
	}

	cmd.Flags().StringVar(&flagIngestSrc, "source", "linear", "Data source: linear|notion|slack")
	cmd.Flags().StringVar(&flagTeam, "team", ingest.DefaultTeamID, "Linear team ID")
	cmd.Flags().StringVar(&flagDatabase, "database", "", "Notion database ID (default: both schedule and review DBs)")
	cmd.Flags().StringVar(&flagChannel, "channel", "", "Slack channel IDs (comma-separated, empty = all)")
	cmd.Flags().BoolVar(&flagDryRun, "dry-run", false, "Fetch data only, do not write to DB")
	cmd.Flags().IntVar(&flagLimit, "limit", 0, "Limit number of items to fetch (0 = all)")
	cmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")
	cmd.Flags().BoolVar(&flagIncremental, "incremental", false, "Only fetch new data since last ingest (uses watermarks)")

	return cmd
}

// parseCommaList splits a comma-separated string into a trimmed slice.
// Empty string returns nil.
func parseCommaList(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	var result []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

func ingestLinear(ctx context.Context, teamID string, dryRun bool, limit int, dbPath string, incremental bool) error {
	// Read API key from env
	apiKey := os.Getenv("LINEAR_API_KEY")
	if apiKey == "" {
		apiKey = readEnvKeyValue("LINEAR_API_KEY")
	}
	if apiKey == "" {
		return fmt.Errorf("LINEAR_API_KEY not set: export LINEAR_API_KEY or add to ~/.hermes/.env")
	}

	ingester := ingest.NewLinearIngester(apiKey, teamID, limit, dryRun)

	// For incremental mode, open GraphStore early to enable watermark tracking
	var gs *store.DuckDBGraphStore
	if incremental && !dryRun {
		cfg, err := config.Load("")
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}
		effectiveDBPath := dbPath
		if effectiveDBPath == "" {
			effectiveDBPath = cfg.DBPath
		}
		gs, err = store.NewDuckDBGraphStore(effectiveDBPath)
		if err != nil {
			return fmt.Errorf("open graph store for watermark: %w", err)
		}
		defer gs.Close()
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

	pipeline, cleanup, err := newPipeline(dbPath, chunk.NewLinearChunker())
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

func ingestNotion(ctx context.Context, database string, dryRun bool, limit int, dbPath string, incremental bool) error {
	// Read API key from env
	apiKey := os.Getenv("NOTION_API_KEY")
	if apiKey == "" {
		apiKey = readEnvKeyValue("NOTION_API_KEY")
	}
	if apiKey == "" {
		return fmt.Errorf("NOTION_API_KEY not set: export NOTION_API_KEY or add to ~/.hermes/.env")
	}

	// Build database list
	var dbs []string
	if database != "" {
		dbs = []string{database}
	}

	ingester := ingest.NewNotionIngester(apiKey, dbs, limit, dryRun)

	// For incremental mode, open GraphStore early to enable watermark tracking
	var gs *store.DuckDBGraphStore
	if incremental && !dryRun {
		cfg, err := config.Load("")
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}
		effectiveDBPath := dbPath
		if effectiveDBPath == "" {
			effectiveDBPath = cfg.DBPath
		}
		gs, err = store.NewDuckDBGraphStore(effectiveDBPath)
		if err != nil {
			return fmt.Errorf("open graph store for watermark: %w", err)
		}
		defer gs.Close()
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

	pipeline, cleanup, err := newPipeline(dbPath, chunk.NewNotionChunker())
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

func printIngestResult(r *ingest.IngestResult) {
	fmt.Println()
	fmt.Printf("Ingest complete:\n")
	fmt.Printf("  Team:     fetched=%v\n", r.TeamFetched)
	fmt.Printf("  Issues:   %d\n", r.IssuesFetched)
	fmt.Printf("  Projects: %d\n", r.ProjectsFetched)
	fmt.Printf("  Users:    %d\n", r.UsersFetched)
	fmt.Printf("  Nodes upserted:  %d\n", r.NodesUpserted)
	fmt.Printf("  Edges upserted:  %d\n", r.EdgesUpserted)
}

func ingestSlack(ctx context.Context, channelIDs []string, dryRun bool, limit int, dbPath string, incremental bool) error {
	// Read API token from env
	apiToken := os.Getenv("SLACK_USER_TOKEN")
	if apiToken == "" {
		apiToken = readEnvKeyValue("SLACK_USER_TOKEN")
	}
	if apiToken == "" {
		return fmt.Errorf("SLACK_USER_TOKEN not set: export SLACK_USER_TOKEN or add to ~/.hermes/.env")
	}

	ingester := ingest.NewSlackIngester(apiToken, channelIDs, limit, dryRun)

	// For incremental mode, open GraphStore early to enable watermark tracking
	var gs *store.DuckDBGraphStore
	if incremental && !dryRun {
		cfg, err := config.Load("")
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}
		effectiveDBPath := dbPath
		if effectiveDBPath == "" {
			effectiveDBPath = cfg.DBPath
		}
		gs, err = store.NewDuckDBGraphStore(effectiveDBPath)
		if err != nil {
			return fmt.Errorf("open graph store for watermark: %w", err)
		}
		defer gs.Close()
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

	pipeline, cleanup, err := newPipeline(dbPath, chunk.NewSlackChunker())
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

func printNotionIngestResult(r *ingest.NotionIngestResult) {
	fmt.Println()
	fmt.Printf("Ingest complete:\n")
	fmt.Printf("  Schedule pages:  %d\n", r.SchedulePagesFetched)
	fmt.Printf("  Review pages:    %d\n", r.ReviewPagesFetched)
	fmt.Printf("  Nodes upserted:  %d\n", r.NodesUpserted)
	fmt.Printf("  Edges upserted:  %d\n", r.EdgesUpserted)
}

func printSlackIngestResult(r *ingest.SlackIngestResult) {
	fmt.Println()
	fmt.Printf("Ingest complete:\n")
	fmt.Printf("  Channels:  %d\n", r.ChannelsFetched)
	fmt.Printf("  Messages:  %d\n", r.MessagesFetched)
	fmt.Printf("  Users:     %d\n", r.UsersFetched)
	fmt.Printf("  Nodes upserted:  %d\n", r.NodesUpserted)
	fmt.Printf("  Edges upserted:  %d\n", r.EdgesUpserted)
}

// readEnvKeyValue reads a specific key from ~/.hermes/.env
func readEnvKeyValue(key string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(home + "/.hermes/.env")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") || line == "" {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.TrimSpace(parts[0])
		v := strings.TrimSpace(parts[1])
		if k == key {
			return v
		}
	}
	return ""
}

// readEnvFile tries to read LINEAR_API_KEY from ~/.hermes/.env
// Deprecated: use readEnvKeyValue instead
func readEnvFile(existing string) string {
	if existing != "" {
		return existing
	}
	return readEnvKeyValue("LINEAR_API_KEY")
}
