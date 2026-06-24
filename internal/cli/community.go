package cli

import (
	"fmt"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/query"
	"github.com/hyuncello/kg/internal/store"
	"github.com/spf13/cobra"
	"github.com/hyuncello/kg/internal/storeinit"
)

func NewCommunityCmd() *cobra.Command {
	var (
		flagDBPath            string
		flagReportAll         bool
		flagReportConcurrency int
	)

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

			gs, cleanup, err := storeinit.OpenGraphStoreOnly(cfg, dbPath)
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

			gs, cleanup, err := storeinit.OpenGraphStoreOnly(cfg, dbPath)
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

			gs, cleanup, err := storeinit.OpenGraphStoreOnly(cfg, dbPath)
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

			gs, cleanup, err := storeinit.OpenGraphStoreOnly(cfg, dbPath)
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

	return communityCmd
}
