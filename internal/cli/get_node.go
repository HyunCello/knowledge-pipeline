package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/hyuncello/kg/config"
	"github.com/spf13/cobra"
	"github.com/hyuncello/kg/internal/storeinit"
)

func NewGetNodeCmd() *cobra.Command {
	var (
		flagJSON   bool
		flagDBPath string
	)

	cmd := &cobra.Command{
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

			gs, cleanup, err := storeinit.OpenGraphStoreOnly(cfg, dbPath)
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
	cmd.Flags().BoolVar(&flagJSON, "json", true, "Output as JSON to stdout (default: true)")
	cmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")

	return cmd
}
