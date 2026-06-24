package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/model"
	"github.com/spf13/cobra"
	"github.com/hyuncello/kg/internal/textutil"
	"github.com/hyuncello/kg/internal/storeinit"
)

func NewHopCmd() *cobra.Command {
	var (
		flagJSON   bool
		flagTopK   int
		flagDepth  int
		flagDBPath string
	)

	cmd := &cobra.Command{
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

			gs, cleanup, err := storeinit.OpenGraphStoreOnly(cfg, dbPath)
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
						r.Relation, r.EdgeTargetID, textutil.Truncate(r.Description, 80))
				} else {
					fmt.Printf("%d. [%s] %s —%s→ [%s] %s\n",
						i+1, r.EdgeSourceID, r.Relation, r.EdgeDesc, r.EdgeTargetID, textutil.Truncate(r.Description, 80))
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&flagJSON, "json", false, "Output as JSON to stdout")
	cmd.Flags().IntVar(&flagTopK, "top-k", 10, "Maximum results")
	cmd.Flags().IntVar(&flagDepth, "depth", 1, "Hop depth: 1 or 2")
	cmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")

	return cmd
}
