package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/extract"
	"github.com/hyuncello/kg/internal/query"
	"github.com/hyuncello/kg/internal/store"
	"github.com/spf13/cobra"
)

var (
	version   = "0.1.0"
	buildDate = "unknown"
	gitCommit = "unknown"
)

func main() {
	var (
		flagJSON        bool
		flagTopK        int
		flagQueryMode   string
		flagDBPath      string
		flagExtractMode string
		flagIngestSrc   string
	)

	rootCmd := &cobra.Command{
		Use:   "hyuncello-kg",
		Short: "hyuncello-kg — Knowledge Graph CLI powered by Go + DuckDB",
		Long: `hyuncello-kg is a high-performance knowledge graph CLI tool.
It provides 3-way parallel search (graph + vector + keyword),
DuckDB-native storage, and LLM-powered entity extraction.`,
	}

	// --- version ---
	versionCmd := &cobra.Command{
		Use:   "version",
		Short: "Print version information",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Printf("hyuncello-kg %s\n", version)
			fmt.Printf("  commit:  %s\n", gitCommit)
			fmt.Printf("  built:   %s\n", buildDate)
			fmt.Printf("  go:      %s\n", goVersion())
		},
	}

	// --- query ---
	queryCmd := &cobra.Command{
		Use:   "query [query-text]",
		Short: "KG²RAG search: graph + vector + keyword → RRF",
		Long: `Perform 3-way parallel search (graph, vector, keyword) and merge results via Reciprocal Rank Fusion.
Results are printed as JSON to stdout when --json is set.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			queryText := args[0]
			cfg, err := config.Load("")
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}

			dbPath := cfg.DBPath
			if flagDBPath != "" {
				dbPath = flagDBPath
			}

			gs, err := store.NewDuckDBGraphStore(dbPath)
			if err != nil {
				return fmt.Errorf("open graph store: %w", err)
			}
			defer gs.Close()

			vs, err := store.NewDuckDBVectorStore(
				dbPath,
				cfg.Embedding.APIBase,
				cfg.Embedding.Model,
				cfg.Embedding.APIKey,
				cfg.Embedding.Dimension,
			)
			if err != nil {
				return fmt.Errorf("open vector store: %w", err)
			}
			defer vs.Close()

			mode := query.PipelineMode(flagQueryMode)
			pipeline := query.NewQueryPipeline(gs, vs, mode)

			result, err := pipeline.Search(queryText, flagTopK)
			if err != nil {
				return fmt.Errorf("search: %w", err)
			}

			if flagJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(result)
			}

			// Human-readable output
			fmt.Printf("Query: %s\n", queryText)
			fmt.Printf("Results: %d (graph=%d, vector=%d, keyword=%d)\n",
				len(result.SearchResults), result.KGCount, result.VectorCount, result.KeywordCount)
			fmt.Println("---")
			for i, r := range result.SearchResults {
				fmt.Printf("%d. [%s] %.4f %s\n", i+1, r.Source, r.Score, truncate(r.Content, 120))
			}
			if result.GraphErr != "" {
				fmt.Printf("graph error: %s\n", result.GraphErr)
			}
			if result.VectorErr != "" {
				fmt.Printf("vector error: %s\n", result.VectorErr)
			}
			if result.KeywordErr != "" {
				fmt.Printf("keyword error: %s\n", result.KeywordErr)
			}
			return nil
		},
	}
	queryCmd.Flags().BoolVar(&flagJSON, "json", false, "Output as JSON to stdout")
	queryCmd.Flags().IntVar(&flagTopK, "top-k", 10, "Maximum number of results")
	queryCmd.Flags().StringVar(&flagQueryMode, "mode", "all", "Search mode: all|graph|vector|keyword")
	queryCmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")

	// --- stats ---
	statsCmd := &cobra.Command{
		Use:   "stats",
		Short: "Print knowledge graph statistics",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load("")
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			dbPath := cfg.DBPath
			if flagDBPath != "" {
				dbPath = flagDBPath
			}

			gs, err := store.NewDuckDBGraphStore(dbPath)
			if err != nil {
				return fmt.Errorf("open graph store: %w", err)
			}
			defer gs.Close()

			stats, err := gs.Stats()
			if err != nil {
				return fmt.Errorf("get stats: %w", err)
			}

			if flagJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(stats)
			}

			fmt.Printf("Nodes: %d\n", stats.Nodes)
			fmt.Printf("Edges: %d\n", stats.Edges)
			fmt.Printf("VDB:   %d\n", stats.VDB)
			if stats.SourceDist != nil {
				for kind, dist := range stats.SourceDist {
					fmt.Printf("\n%s sources:\n", kind)
					for src, cnt := range dist {
						fmt.Printf("  %s: %d\n", src, cnt)
					}
				}
			}
			return nil
		},
	}
	statsCmd.Flags().BoolVar(&flagJSON, "json", false, "Output as JSON to stdout")
	statsCmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")

	// --- hop ---
	hopCmd := &cobra.Command{
		Use:   "hop [node-id]",
		Short: "1-hop graph traversal from a node",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load("")
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			dbPath := cfg.DBPath
			if flagDBPath != "" {
				dbPath = flagDBPath
			}

			gs, err := store.NewDuckDBGraphStore(dbPath)
			if err != nil {
				return fmt.Errorf("open graph store: %w", err)
			}
			defer gs.Close()

			results, err := gs.Search1Hop(args[0], "", flagTopK)
			if err != nil {
				return fmt.Errorf("search1hop: %w", err)
			}

			if flagJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(results)
			}

			fmt.Printf("1-Hop from: %s (%d results)\n", args[0], len(results))
			for i, r := range results {
				fmt.Printf("%d. [%s] %s —%s→ [%s] %s\n",
					i+1, r.EdgeSourceID, r.Relation, r.EdgeDesc, r.EdgeTargetID, truncate(r.Description, 80))
			}
			return nil
		},
	}
	hopCmd.Flags().BoolVar(&flagJSON, "json", false, "Output as JSON to stdout")
	hopCmd.Flags().IntVar(&flagTopK, "top-k", 10, "Maximum results")
	hopCmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")

	// --- get-node ---
	getNodeCmd := &cobra.Command{
		Use:   "get-node [node-id]",
		Short: "Retrieve a node by ID",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load("")
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			dbPath := cfg.DBPath
			if flagDBPath != "" {
				dbPath = flagDBPath
			}

			gs, err := store.NewDuckDBGraphStore(dbPath)
			if err != nil {
				return fmt.Errorf("open graph store: %w", err)
			}
			defer gs.Close()

			node, err := gs.GetNode(args[0])
			if err != nil {
				return fmt.Errorf("get node: %w", err)
			}

			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(node)
		},
	}
	getNodeCmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")

	// --- extract ---
	extractCmd := &cobra.Command{
		Use:   "extract [text]",
		Short: "Extract entities from text (GLiNER + Kiwi + MeCab pipeline)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			text := args[0]
			cfg, err := config.Load("")
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}

			method := flagExtractMode
			if method == "" {
				method = "pipeline"
			}

			var result *extract.ExtractResult
			switch method {
			case "pipeline":
				ext := extract.NewPipelineExtractor(cfg.NER.GlinerURL, cfg.NER.KiwiURL)
				result, err = ext.Extract(text)
			case "mecab":
				ext := extract.NewMecabExtractor()
				result, err = ext.Extract(text)
			case "llm":
				ext := extract.NewLLMExtractor(cfg.Embedding.APIBase, cfg.Embedding.Model, cfg.Embedding.APIKey)
				result, err = ext.Extract(text)
			default: // pipeline
				ext := extract.NewPipelineExtractor(cfg.NER.GlinerURL, cfg.NER.KiwiURL)
				result, err = ext.Extract(text)
			}

			if err != nil {
				return fmt.Errorf("extract: %w", err)
			}

			if flagJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(result)
			}

			fmt.Printf("Extracted %d entities (method=%s)\n", result.Count, result.Method)
			for i, e := range result.Entities {
				fmt.Printf("%d. [%s] %s — %s\n", i+1, e.Type, e.Name, truncate(e.Description, 80))
			}
			return nil
		},
	}
	extractCmd.Flags().BoolVar(&flagJSON, "json", false, "Output as JSON to stdout")
	extractCmd.Flags().StringVar(&flagExtractMode, "mode", "pipeline", "Extraction mode: pipeline|mecab|llm")

	// --- ingest ---
	ingestCmd := &cobra.Command{
		Use:   "ingest",
		Short: "Ingest external data into KG (Linear, Notion, Slack)",
		RunE: func(cmd *cobra.Command, args []string) error {
			source := flagIngestSrc
			if source == "" {
				source = "linear"
			}
			cfg, err := config.Load("")
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			dbPath := cfg.DBPath
			if flagDBPath != "" {
				dbPath = flagDBPath
			}

			gs, err := store.NewDuckDBGraphStore(dbPath)
			if err != nil {
				return fmt.Errorf("open graph store: %w", err)
			}
			defer gs.Close()

			// For now, just report stats — actual ingest logic in Phase 3
			stats, err := gs.Stats()
			if err != nil {
				return fmt.Errorf("get stats: %w", err)
			}

			fmt.Printf("Ingest source: %s\n", source)
			fmt.Printf("Current KG: %d nodes, %d edges\n", stats.Nodes, stats.Edges)
			fmt.Println("Note: Actual ingest logic coming in Phase 3")

			return nil
		},
	}
	ingestCmd.Flags().StringVar(&flagIngestSrc, "source", "linear", "Data source: linear|notion|slack")

	// --- alembic ---
	alembicCmd := &cobra.Command{
		Use:   "alembic [user-text]",
		Short: "Extract entities from conversation and insert into KG",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			text := args[0]
			cfg, err := config.Load("")
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}

			// Extract
			ext := extract.NewPipelineExtractor(cfg.NER.GlinerURL, cfg.NER.KiwiURL)
			result, err := ext.Extract(text)
			if err != nil {
				return fmt.Errorf("extract: %w", err)
			}

			if flagJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(result)
			}

			fmt.Printf("alembic: extracted %d entities (method=%s)\n", result.Count, result.Method)
			for i, e := range result.Entities {
				fmt.Printf("%d. [%s] %s\n", i+1, e.Type, e.Name)
			}
			return nil
		},
	}
	alembicCmd.Flags().BoolVar(&flagJSON, "json", false, "Output as JSON to stdout")

	rootCmd.AddCommand(versionCmd, queryCmd, statsCmd, hopCmd, getNodeCmd, extractCmd, ingestCmd, alembicCmd, newReindexCmd())

	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

func goVersion() string {
	return "1.26.4"
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
