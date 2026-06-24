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
		flagJSON              bool
		flagTopK              int
		flagDepth             int
		flagQueryMode         string
		flagDBPath            string
		flagGleaning          int
		flagExtractMode        string
		flagReportAll         bool
		flagReportConcurrency int
		flagRerank            bool
		flagMaxTokens         int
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

			gs, vs, cleanup, err := openStores(cfg, dbPath)
			if err != nil {
				return err
			}
			defer cleanup()

			mode := query.PipelineMode(flagQueryMode)
			pipeline := query.NewQueryPipeline(gs, vs, mode)
			pipeline.SetGraphDepth(flagDepth)

			if flagRerank && cfg.LLM.APIBase != "" {
				pipeline.SetReranker(query.NewReranker(cfg.LLM.APIBase, cfg.LLM.Model, cfg.LLM.APIKey))
			}

			// Token budget: default 32768 (generous for 1M context), 0 to disable
			pipeline.SetTokenBudget(query.NewTokenBudget(flagMaxTokens))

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
	queryCmd.Flags().StringVar(&flagQueryMode, "mode", "all", "Search mode: all|graph|vector|keyword|community")
	queryCmd.Flags().IntVar(&flagDepth, "depth", 1, "Graph traversal depth: 1 or 2")
	queryCmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")
	queryCmd.Flags().BoolVar(&flagRerank, "rerank", false, "LLM-based reranking of RRF results")
	queryCmd.Flags().IntVar(&flagMaxTokens, "max-tokens", 0, "Token budget for search results (0=default 32768, -1=disabled)")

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

			gs, cleanup, err := openGraphStoreOnly(cfg, dbPath)
			if err != nil {
				return err
			}
			defer cleanup()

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
		Short: "Graph traversal from a node (1-hop or 2-hop)",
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

			gs, cleanup, err := openGraphStoreOnly(cfg, dbPath)
			if err != nil {
				return err
			}
			defer cleanup()

			var results []model.HopResult
			if flagDepth == 2 {
				results, err = gs.Search2Hop(args[0], "", flagTopK)
			} else {
				results, err = gs.Search1Hop(args[0], "", flagTopK)
			}
			if err != nil {
				return fmt.Errorf("search: %w", err)
			}

			if flagJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(results)
			}

			hopLabel := "1-Hop"
			if flagDepth == 2 {
				hopLabel = "2-Hop"
			}
			fmt.Printf("%s from: %s (%d results)\n", hopLabel, args[0], len(results))
			for i, r := range results {
				if r.Hop == 2 && r.IntermediateID != "" {
					fmt.Printf("%d. [%s] —[%s]→ [%s] —[%s]→ [%s] %s\n",
						i+1, r.EdgeSourceID, r.Hop1Relation, r.IntermediateID,
						r.Relation, r.EdgeTargetID, truncate(r.Description, 80))
				} else {
					fmt.Printf("%d. [%s] %s —%s→ [%s] %s\n",
						i+1, r.EdgeSourceID, r.Relation, r.EdgeDesc, r.EdgeTargetID, truncate(r.Description, 80))
				}
			}
			return nil
		},
	}
	hopCmd.Flags().BoolVar(&flagJSON, "json", false, "Output as JSON to stdout")
	hopCmd.Flags().IntVar(&flagTopK, "top-k", 10, "Maximum results")
	hopCmd.Flags().IntVar(&flagDepth, "depth", 1, "Hop depth: 1 or 2")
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

			gs, cleanup, err := openGraphStoreOnly(cfg, dbPath)
			if err != nil {
				return err
			}
			defer cleanup()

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
		Short: "Extract entities from text (LLM, NER pipeline, or hybrid)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			text := args[0]
			cfg, err := config.Load("")
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}

			var result *extract.ExtractResult

			switch flagExtractMode {
			case "ner":
				// NER pipeline only (GLiNER + Kiwi, 2-tier, local)
				pe := extract.NewPipelineExtractor(cfg.NER.GlinerURL, cfg.NER.KiwiURL)
				result, err = pe.Extract(text)

			case "hybrid":
				// NER + LLM hybrid (NER hints → LLM 1 call)
				pe := extract.NewPipelineExtractor(cfg.NER.GlinerURL, cfg.NER.KiwiURL)
				llm := extract.NewLLMExtractor(cfg.LLM.APIBase, cfg.LLM.Model, cfg.LLM.APIKey)
				if flagGleaning > 0 {
					n := flagGleaning
					if n > 3 {
						n = 3
					}
					llm.SetMaxGleaning(n)
				}
				hybrid := extract.NewHybridExtractor(pe, llm)
				result, err = hybrid.ExtractEntitiesAndRelations(text)

			default:
				// LLM extraction (default)
				ext := extract.NewLLMExtractor(cfg.LLM.APIBase, cfg.LLM.Model, cfg.LLM.APIKey)
				if flagGleaning > 0 {
					n := flagGleaning
					if n > 3 {
						n = 3
					}
					ext.SetMaxGleaning(n)
				}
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
	extractCmd.Flags().IntVar(&flagGleaning, "gleaning", 0, "Max gleaning iterations (0=disabled, max 3)")
	extractCmd.Flags().StringVar(&flagExtractMode, "mode", "llm", "Extraction mode: llm (default) | ner (GLiNER+Kiwi) | hybrid (NER+LLM)")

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

			gs, cleanup, err := openGraphStoreOnly(cfg, dbPath)
			if err != nil {
				return err
			}
			defer cleanup()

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

	// --- alembic (NER+LLM hybrid) ---
	alembicCmd := &cobra.Command{
		Use:   "alembic [user-text]",
		Short: "Extract entities+relations from conversation and insert into KG",
		Long: `NER+LLM hybrid: NER (GLiNER+Kiwi, local) extracts entity hints,
then LLM (1 call) extracts entities AND relations using NER hints.
Upserts results into Neo4j (or DuckDB fallback).`,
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

			// Step 1: NER+LLM hybrid extraction
			if cfg.LLM.APIBase == "" {
				return fmt.Errorf("LLM API base not configured")
			}
			pe := extract.NewPipelineExtractor(cfg.NER.GlinerURL, cfg.NER.KiwiURL)
			llm := extract.NewLLMExtractor(cfg.LLM.APIBase, cfg.LLM.Model, cfg.LLM.APIKey)
			hybrid := extract.NewHybridExtractor(pe, llm)
			extResult, err := hybrid.ExtractEntitiesAndRelations(text)
			if err != nil {
				return fmt.Errorf("hybrid extract: %w", err)
			}

			if len(extResult.Entities) == 0 {
				if flagJSON {
					enc := json.NewEncoder(os.Stdout)
					enc.SetIndent("", "  ")
					return enc.Encode(map[string]any{"extracted": 0, "inserted": 0})
				}
				fmt.Println("alembic: no entities extracted")
				return nil
			}

			// Step 2: Convert entities → nodes + upsert
			gs, cleanup, err := openGraphStoreOnly(cfg, dbPath)
			if err != nil {
				return err
			}
			defer cleanup()

			inserted := 0
			updated := 0
			for _, e := range extResult.Entities {
				node := &model.Node{
					NodeID:      e.Name,
					EntityType:  e.Type,
					Description: e.Description,
					Source:      "hermes",
					Confidence:  e.Confidence,
					Rank:        "normal",
					CreatedBy:   "hermes",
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

			// Step 3: Upsert relations → edges
			edgesUpserted := 0
			for _, rel := range extResult.Relations {
				edge := &model.Edge{
					EdgeID:     fmt.Sprintf("%s|%s|%s", rel.Subject, rel.Predicate, rel.Object),
					SourceID:   rel.Subject,
					TargetID:   rel.Object,
					Relation:   rel.Predicate,
					Description: rel.Description,
					Confidence: rel.Confidence,
					Source:     "hermes",
					Rank:       "normal",
					CreatedBy:  "hermes",
				}
				created, err := gs.UpsertEdge(edge)
				if err != nil {
					fmt.Fprintf(os.Stderr, "alembic: edge upsert %s→%s failed: %v\n", rel.Subject, rel.Object, err)
					continue
				}
				if created {
					edgesUpserted++
				}
			}

			if flagJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(map[string]any{
					"extracted": len(extResult.Entities),
					"inserted":  inserted,
					"updated":   updated,
					"edges":     edgesUpserted,
					"method":    "lightrag",
					"entities":  extResult.Entities,
					"relations": extResult.Relations,
				})
			}

			fmt.Printf("alembic: extracted %d → inserted %d, updated %d, edges %d (method=hybrid)\n",
				len(extResult.Entities), inserted, updated, edgesUpserted)
			for i, e := range extResult.Entities {
				fmt.Printf("%d. [%s] %s — %s\n", i+1, e.Type, e.Name, e.Description)
			}
			if len(extResult.Relations) > 0 {
				fmt.Println("Relations:")
				for i, r := range extResult.Relations {
					fmt.Printf("  %d. %s —%s→ %s (conf=%.2f)\n", i+1, r.Subject, r.Predicate, r.Object, r.Confidence)
				}
			}
			return nil
		},
	}
	alembicCmd.Flags().BoolVar(&flagJSON, "json", false, "Output as JSON to stdout")
	alembicCmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")

	// --- community ---
	communityCmd := &cobra.Command{
		Use:   "community",
		Short: "Community detection and management",
	}

	// community detect
	communityDetectCmd := &cobra.Command{
		Use:   "detect",
		Short: "Run Louvain community detection on the graph",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load("")
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			dbPath := cfg.DBPath
			if flagDBPath != "" {
				dbPath = flagDBPath
			}

			gs, cleanup, err := openGraphStoreOnly(cfg, dbPath)
			if err != nil {
				return err
			}
			defer cleanup()

			ss, ok := gs.(store.SearchStore)
			if !ok {
				return fmt.Errorf("graph store does not implement SearchStore")
			}

			graph, err := query.LoadGraphFromStore(ss)
			if err != nil {
				return fmt.Errorf("load graph: %w", err)
			}

			fmt.Printf("Graph: %d nodes, %d edges (total weight: %.1f)\n", len(graph.Nodes), len(graph.AdjList)/2, graph.TotalWeight/2)

			detector := query.NewLouvainDetector(graph)
			communities := detector.Detect(3)

			if err := query.SaveCommunities(ss, communities); err != nil {
				return fmt.Errorf("save communities: %w", err)
			}

			fmt.Printf("Detected %d communities (singletons filtered)\n", len(communities))
			for i, c := range communities {
				fmt.Printf("%d. Community #%d: %d nodes, %d edges, Q=%.4f\n",
					i+1, c.ID, len(c.Nodes), c.EdgeCount, c.Modularity)
				// Show first 5 members
				show := 5
				if len(c.Nodes) < show {
					show = len(c.Nodes)
				}
				for j := 0; j < show; j++ {
					fmt.Printf("   - %s\n", c.Nodes[j])
				}
				if len(c.Nodes) > show {
					fmt.Printf("   ... and %d more\n", len(c.Nodes)-show)
				}
			}
			return nil
		},
	}
	communityDetectCmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")

	// community list
	communityListCmd := &cobra.Command{
		Use:   "list",
		Short: "List all communities",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load("")
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			dbPath := cfg.DBPath
			if flagDBPath != "" {
				dbPath = flagDBPath
			}

			gs, cleanup, err := openGraphStoreOnly(cfg, dbPath)
			if err != nil {
				return err
			}
			defer cleanup()

			ss, ok := gs.(store.SearchStore)
			if !ok {
				return fmt.Errorf("graph store does not implement SearchStore")
			}

			communities, err := query.ListCommunities(ss)
			if err != nil {
				return fmt.Errorf("list communities: %w", err)
			}

			if len(communities) == 0 {
				fmt.Println("No communities found. Run 'community detect' first.")
				return nil
			}

			fmt.Printf("Communities (%d):\n", len(communities))
			for _, c := range communities {
				fmt.Printf("  #%d: %d nodes, %d edges, Q=%.4f\n", c.ID, c.NodeCount, c.EdgeCount, c.Modularity)
			}
			return nil
		},
	}
	communityListCmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")

	// community show [id]
	communityShowCmd := &cobra.Command{
		Use:   "show [community-id]",
		Short: "Show members and report of a community",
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

			gs, cleanup, err := openGraphStoreOnly(cfg, dbPath)
			if err != nil {
				return err
			}
			defer cleanup()

			ss, ok := gs.(store.SearchStore)
			if !ok {
				return fmt.Errorf("graph store does not implement SearchStore")
			}

			var commID int
			fmt.Sscanf(args[0], "%d", &commID)

			members, err := query.GetCommunityMembers(ss, commID)
			if err != nil {
				return fmt.Errorf("get members: %w", err)
			}

			fmt.Printf("Community #%d (%d members):\n", commID, len(members))
			for _, m := range members {
				// Get node type
				node, err := gs.GetNode(m)
				if err == nil {
					fmt.Printf("  - [%s] %s\n", node.EntityType, m)
				} else {
					fmt.Printf("  - %s\n", m)
				}
			}

			// Check for report
			title, summary, _ := ss.GetCommunityReportTitleSummary(commID)
			if title != "" || summary != "" {
				fmt.Printf("\nReport:\n")
				if title != "" {
					fmt.Printf("  Title: %s\n", title)
				}
				if summary != "" {
					fmt.Printf("  Summary: %s\n", summary)
				}
			}
			return nil
		},
	}
	communityShowCmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")

	// community report [id] / --all
	communityReportCmd := &cobra.Command{
		Use:   "report [community-id]",
		Short: "Generate LLM reports for communities",
		Long:  `Generate LLM-powered summaries for communities. Pass a community ID to generate a single report, or use --all to batch-generate for all communities.`,
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load("")
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			dbPath := cfg.DBPath
			if flagDBPath != "" {
				dbPath = flagDBPath
			}

			gs, cleanup, err := openGraphStoreOnly(cfg, dbPath)
			if err != nil {
				return err
			}
			defer cleanup()

			ss, ok := gs.(store.SearchStore)
			if !ok {
				return fmt.Errorf("graph store does not implement SearchStore")
			}

			if cfg.LLM.APIBase == "" {
				return fmt.Errorf("LLM not configured (set llm.api_base in config or HYKG_LLM_API_BASE env)")
			}

			gen := query.NewCommunityReportGenerator(cfg.LLM.APIBase, cfg.LLM.Model, cfg.LLM.APIKey)

			if flagReportAll {
				concurrency := 4
				if flagReportConcurrency > 0 {
					concurrency = flagReportConcurrency
				}
				fmt.Printf("Generating reports for all communities (concurrency=%d)...\n", concurrency)
				reports, err := gen.GenerateAllReports(ss, gs, concurrency)
				if err != nil {
					return fmt.Errorf("generate all reports: %w", err)
				}
				fmt.Printf("Generated %d reports\n", len(reports))
				for _, r := range reports {
					fmt.Printf("  #%d: %s\n", r.CommunityID, r.Title)
				}
			} else if len(args) == 1 {
				var commID int
				fmt.Sscanf(args[0], "%d", &commID)
				fmt.Printf("Generating report for community #%d...\n", commID)
				report, err := gen.GenerateReport(ss, gs, commID)
				if err != nil {
					return fmt.Errorf("generate report: %w", err)
				}
				if report == nil {
					fmt.Printf("Community #%d not found or has no members\n", commID)
					return nil
				}
				fmt.Printf("Title: %s\n", report.Title)
				fmt.Printf("Summary: %s\n", report.Summary)
				fmt.Printf("Key entities: %v\n", report.KeyEntities)
			} else {
				return fmt.Errorf("pass a community ID or use --all")
			}
			return nil
		},
	}
	communityReportCmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")
	communityReportCmd.Flags().BoolVar(&flagReportAll, "all", false, "Generate reports for all communities")
	communityReportCmd.Flags().IntVar(&flagReportConcurrency, "concurrency", 4, "Number of concurrent LLM calls (with --all)")

	communityCmd.AddCommand(communityDetectCmd, communityListCmd, communityShowCmd, communityReportCmd)

	// --- mcp ---
	mcpCmd := &cobra.Command{
		Use:   "mcp",
		Short: "Start MCP server (stdio or http transport) exposing KG tools to AI agents",
		Long: `Start a Model Context Protocol (MCP) server.

Exposes the following tools to MCP clients (e.g. Hermes, Claude Desktop):
  - search:    KG²RAG search (graph + vector + keyword → RRF)
  - get_node:  Retrieve a node by ID or description
  - hop:       1-hop or 2-hop graph traversal
  - stats:     Knowledge graph statistics

Transports:
  stdio (default):  For local clients that spawn the binary as a subprocess
  http:              For remote clients — listens on --addr (default :9100)
                     Endpoint: http://<addr>/mcp

Configuration is loaded from the same config.yaml / env vars as the rest of the CLI.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			t, _ := cmd.Flags().GetString("transport")
			addr, _ := cmd.Flags().GetString("addr")
			return runMCP(MCPTransport(t), addr)
		},
	}
	mcpCmd.Flags().String("transport", "stdio", "Transport: stdio or http")
	mcpCmd.Flags().String("addr", ":9100", "Listen address for http transport (e.g. :9100 or 127.0.0.1:9100)")

	rootCmd.AddCommand(versionCmd, queryCmd, statsCmd, hopCmd, getNodeCmd, extractCmd, insertCmd, newIngestCmd(), alembicCmd, communityCmd, mcpCmd, newMigrateCmd())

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
