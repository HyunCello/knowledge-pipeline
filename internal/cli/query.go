package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/query"
	"github.com/spf13/cobra"
	"github.com/hyuncello/kg/internal/textutil"
	"github.com/hyuncello/kg/internal/storeinit"
)

func NewQueryCmd() *cobra.Command {
	var (
		flagJSON      bool
		flagTopK      int
		flagDepth     int
		flagQueryMode string
		flagDBPath    string
		flagRerank    bool
		flagMaxTokens int
	)

	cmd := &cobra.Command{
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

			gs, vs, cleanup, err := storeinit.OpenStores(cfg, dbPath)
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
				fmt.Printf("%d. [%s] %.4f %s\n", i+1, r.Source, r.Score, textutil.Truncate(r.Content, 120))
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
	cmd.Flags().BoolVar(&flagJSON, "json", false, "Output as JSON to stdout")
	cmd.Flags().IntVar(&flagTopK, "top-k", 10, "Maximum number of results")
	cmd.Flags().StringVar(&flagQueryMode, "mode", "all", "Search mode: all|graph|vector|keyword|community")
	cmd.Flags().IntVar(&flagDepth, "depth", 1, "Graph traversal depth: 1 or 2")
	cmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")
	cmd.Flags().BoolVar(&flagRerank, "rerank", false, "LLM-based reranking of RRF results")
	cmd.Flags().IntVar(&flagMaxTokens, "max-tokens", 0, "Token budget for search results (0=default 32768, -1=disabled)")

	return cmd
}
