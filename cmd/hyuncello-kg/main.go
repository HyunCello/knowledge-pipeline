package main

import (
	"encoding/json"
	"fmt"
	"os"
	"unicode/utf8"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/extract"
	"github.com/hyuncello/kg/internal/model"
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
		Use:   "get-node [node-id-or-name]",
		Short: "Retrieve a node by ID or description",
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

			// Try UUID first, then description
			node, err := gs.GetNode(args[0])
			if err != nil {
				node, err = gs.GetNodeByDescription(args[0])
				if err != nil {
					return fmt.Errorf("get node: not found by id or description: %q", args[0])
				}
			}

			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(node)
		},
	}
	getNodeCmd.Flags().BoolVar(&flagJSON, "json", true, "Output as JSON to stdout (default: true)")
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
				ext := extract.NewMecabExtractor("")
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

	// --- insert ---
	var (
		flagInsType        string
		flagInsDesc        string
		flagInsSource      string
		flagInsRelSource   string
		flagInsRelTarget   string
		flagInsRelType     string
		flagInsConfidence  float64
	)
	insertCmd := &cobra.Command{
		Use:   "insert [entity-name]",
		Short: "Insert or update an entity (and optional relation) into KG",
		Long: `Insert a node into the knowledge graph. If a relation is specified,
an edge is also created. Existing nodes are updated (upsert).

Examples:
  hyuncello-kg insert "김유현" --type person --desc "SW2 팀장"
  hyuncello-kg insert "Alice" --type project --rel-source "Alice" --rel-target "김유현" --rel-type "member_of"`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			entityName := args[0]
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

			// --- Upsert node ---
			node := &model.Node{
				NodeID:     entityName,
				EntityType: flagInsType,
				Description: flagInsDesc,
				Source:      flagInsSource,
				Confidence: flagInsConfidence,
				Rank:       "normal",
				CreatedBy:  "hyuncello-kg-cli",
			}
			if node.EntityType == "" {
				node.EntityType = "unknown"
			}
			if node.Source == "" {
				node.Source = "manual"
			}

			created, err := gs.UpsertNode(node)
			if err != nil {
				return fmt.Errorf("upsert node: %w", err)
			}

			result := map[string]any{
				"entity":  entityName,
				"created": created,
				"type":    node.EntityType,
			}

			// --- Upsert edge (optional) ---
			if flagInsRelSource != "" && flagInsRelTarget != "" && flagInsRelType != "" {
				edgeID := fmt.Sprintf("%s|%s|%s", flagInsRelSource, flagInsRelType, flagInsRelTarget)
				edge := &model.Edge{
					EdgeID:   edgeID,
					SourceID: flagInsRelSource,
					TargetID: flagInsRelTarget,
					Relation: flagInsRelType,
					Source:   node.Source,
					Weight:   node.Confidence,
				}
				edgeCreated, err := gs.UpsertEdge(edge)
				if err != nil {
					return fmt.Errorf("upsert edge: %w", err)
				}
				result["edge_created"] = edgeCreated
				result["relation"] = flagInsRelType
			}

			if flagJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(result)
			}

			action := "updated"
			if created {
				action = "created"
			}
			fmt.Printf("Node %q %s (type=%s)\n", entityName, action, node.EntityType)
			if flagInsRelSource != "" && flagInsRelTarget != "" {
				fmt.Printf("Edge: %s —%s→ %s\n", flagInsRelSource, flagInsRelType, flagInsRelTarget)
			}
			return nil
		},
	}
	insertCmd.Flags().BoolVar(&flagJSON, "json", false, "Output as JSON to stdout")
	insertCmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")
	insertCmd.Flags().StringVar(&flagInsType, "type", "", "Entity type (person/organization/tech/concept...)")
	insertCmd.Flags().StringVar(&flagInsDesc, "desc", "", "Entity description")
	insertCmd.Flags().StringVar(&flagInsSource, "source", "", "Data source (slack/linear/notion/manual...)")
	insertCmd.Flags().StringVar(&flagInsRelSource, "rel-source", "", "Relation source entity (for edge)")
	insertCmd.Flags().StringVar(&flagInsRelTarget, "rel-target", "", "Relation target entity (for edge)")
	insertCmd.Flags().StringVar(&flagInsRelType, "rel-type", "", "Relation type (for edge)")
	insertCmd.Flags().Float64Var(&flagInsConfidence, "confidence", 0.5, "Confidence score (0.0-1.0)")

	// --- alembic ---
	alembicCmd := &cobra.Command{
		Use:   "alembic [user-text]",
		Short: "Extract entities from conversation and insert into KG",
		Long: `Full pipeline: NER extraction → entity dedup → KG upsert.
Runs the 3-tier NER pipeline on the input text, converts extracted
entities to KG nodes, and upserts them into DuckDB.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			text := args[0]
			cfg, err := config.Load("")
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			dbPath := cfg.DBPath
			if flagDBPath != "" {
				dbPath = flagDBPath
			}

			// Step 1: Extract
			ext := extract.NewPipelineExtractor(cfg.NER.GlinerURL, cfg.NER.KiwiURL)
			extResult, err := ext.Extract(text)
			if err != nil {
				return fmt.Errorf("extract: %w", err)
			}

			if extResult.Count == 0 {
				if flagJSON {
					enc := json.NewEncoder(os.Stdout)
					enc.SetIndent("", "  ")
					return enc.Encode(map[string]any{"extracted": 0, "inserted": 0})
				}
				fmt.Println("alembic: no entities extracted")
				return nil
			}

			// Step 2: Convert entities → nodes + upsert
			gs, err := store.NewDuckDBGraphStore(dbPath)
			if err != nil {
				return fmt.Errorf("open graph store: %w", err)
			}
			defer gs.Close()

			inserted := 0
			updated := 0
			for _, e := range extResult.Entities {
				node := &model.Node{
					NodeID:      e.Name,
					EntityType:  e.Type,
					Description: e.Description,
					Source:      e.Source,
					Confidence:  e.Confidence,
					Rank:        "normal",
					CreatedBy:   "alembic",
				}
				created, err := gs.UpsertNode(node)
				if err != nil {
					fmt.Fprintf(os.Stderr, "alembic: upsert %q failed: %v\n", e.Name, err)
					continue
				}
				if created {
					inserted++
				} else {
					updated++
				}
			}

			if flagJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(map[string]any{
					"extracted": extResult.Count,
					"inserted":  inserted,
					"updated":   updated,
					"method":    extResult.Method,
					"entities":  extResult.Entities,
				})
			}

			fmt.Printf("alembic: extracted %d → inserted %d, updated %d (method=%s)\n",
				extResult.Count, inserted, updated, extResult.Method)
			for i, e := range extResult.Entities {
				fmt.Printf("%d. [%s] %s\n", i+1, e.Type, e.Name)
			}
			return nil
		},
	}
	alembicCmd.Flags().BoolVar(&flagJSON, "json", false, "Output as JSON to stdout")
	alembicCmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")

	rootCmd.AddCommand(versionCmd, queryCmd, statsCmd, hopCmd, getNodeCmd, extractCmd, insertCmd, newIngestCmd(), alembicCmd)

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
	// Walk backwards from maxLen to find a valid rune boundary
	i := maxLen
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i] + "..."
}
