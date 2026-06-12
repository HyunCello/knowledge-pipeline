package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/reindex"
	"github.com/spf13/cobra"
)

// newReindexCmd creates the 'reindex' subcommand.
func newReindexCmd() *cobra.Command {
	var (
		flagSource   string
		flagDryRun   bool
		flagBatchSize int
		flagDBPath   string
		flagMaxChunk int
		flagOverlap  int
	)

	cmd := &cobra.Command{
		Use:   "reindex",
		Short: "Rebuild the vector database from source data",
		Long: `Reindex rebuilds the vector database (vdb) from original source data.
It reads raw documents, chunks them, computes embeddings, and inserts
into the DuckDB vdb table.

Sources:
  - kg:       Read from KG nodes (produces VDB from existing KG data)
  - slack:    Read from Slack API (Phase 2 — not yet implemented)
  - linear:   Read from Linear API (Phase 2 — not yet implemented)
  - notion:   Read from Notion API (Phase 2 — not yet implemented)
  - all:      Process all enabled sources`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Load config
			cfg, err := config.Load("")
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}

			dbPath := cfg.DBPath
			if flagDBPath != "" {
				dbPath = flagDBPath
			}

			// Determine embedding API key
			apiKey := cfg.Embedding.APIKey
			if apiKey == "" {
				apiKey = os.Getenv("HYKG_EMBED_API_KEY")
			}

			if apiKey == "" && !flagDryRun {
				return fmt.Errorf("embedding API key required: set HYKG_EMBED_API_KEY or embedding.api_key in config")
			}

			// Validate source
			validSources := map[string]bool{
				"kg":     true,
				"slack":  true,
				"linear": true,
				"notion": true,
				"all":    true,
			}
			if !validSources[flagSource] {
				return fmt.Errorf("invalid source %q: must be one of kg, slack, linear, notion, all", flagSource)
			}

			// Determine which sources to process
			sourceList := []string{flagSource}
			if flagSource == "all" {
				sourceList = []string{"kg", "slack", "linear", "notion"}
			}

			// Create reindexer
			reidx, err := reindex.NewReindexer(
				dbPath,
				cfg.Embedding.APIBase,
				apiKey,
				cfg.Embedding.Model,
				cfg.Embedding.Dimension,
				flagBatchSize,
				flagDryRun,
			)
			if err != nil {
				return fmt.Errorf("create reindexer: %w", err)
			}
			defer reidx.Close()

			// Create ingesters for requested sources
			var ingesters []reindex.Ingester
			for _, src := range sourceList {
				switch src {
				case "kg":
					kgIng, err := reindex.NewKGIngester(dbPath)
					if err != nil {
						return fmt.Errorf("create kg ingester: %w", err)
					}
					defer kgIng.Close()
					ingesters = append(ingesters, kgIng)

				case "slack":
					token := os.Getenv("SLACK_USER_TOKEN")
					if token == "" {
						token = os.Getenv("SLACK_BOT_TOKEN")
					}
					// SlackIngester moved to internal/ingest (KG pipeline); Phase 2 reindex stub removed
					_ = token
					fmt.Fprintln(os.Stderr, "warning: slack reindex not yet implemented (Phase 2)")
					// ing := reindex.NewSlackIngester(token, flagMaxChunk, flagOverlap)
					// ingesters = append(ingesters, ing)

				case "linear":
					apiKey := os.Getenv("LINEAR_API_KEY")
					ing := reindex.NewLinearIngester(apiKey, flagMaxChunk, flagOverlap)
					ingesters = append(ingesters, ing)

				case "notion":
					apiKey := os.Getenv("NOTION_API_KEY")
					ing := reindex.NewNotionIngester(apiKey, flagMaxChunk, flagOverlap)
					ingesters = append(ingesters, ing)
				}
			}

			fmt.Printf("Reindexing sources: %s\n", strings.Join(sourceList, ", "))
			fmt.Printf("  batch_size: %d\n", flagBatchSize)
			fmt.Printf("  max_chunk:  %d chars\n", flagMaxChunk)
			fmt.Printf("  overlap:    %d chars\n", flagOverlap)
			fmt.Printf("  dry_run:    %v\n", flagDryRun)
			fmt.Println()

			return reidx.Run(ingesters)
		},
	}

	cmd.Flags().StringVar(&flagSource, "source", "all", "Source to reindex: slack, linear, notion, all")
	cmd.Flags().BoolVar(&flagDryRun, "dry-run", false, "Dry-run: chunk only, no embedding or DB changes")
	cmd.Flags().IntVar(&flagBatchSize, "batch-size", 32, "Embedding API batch size")
	cmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")
	cmd.Flags().IntVar(&flagMaxChunk, "max-chunk", 800, "Maximum chunk size in characters")
	cmd.Flags().IntVar(&flagOverlap, "overlap", 100, "Chunk overlap in characters")

	return cmd
}

// expandHome expands ~ to the home directory.
func expandHome(path string) string {
	if len(path) > 0 && path[0] == '~' {
		home, _ := os.UserHomeDir()
		return home + path[1:]
	}
	return path
}
