package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/hyuncello/kg/config"
	"github.com/spf13/cobra"
	"github.com/hyuncello/kg/internal/storeinit"
)

func NewStatsCmd() *cobra.Command {
	var (
		flagJSON   bool
		flagDBPath string
	)

	cmd := &cobra.Command{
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

			gs, cleanup, err := storeinit.OpenGraphStoreOnly(cfg, dbPath)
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
	cmd.Flags().BoolVar(&flagJSON, "json", false, "Output as JSON to stdout")
	cmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")

	return cmd
}
