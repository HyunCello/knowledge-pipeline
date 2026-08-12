package cli

import (
	"context"
	"fmt"
	"os"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/ingest"
	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
	"github.com/spf13/cobra"
)

// NewDefragCmd creates the `hyuncello-kg defrag` command.
// This command analyzes and repairs fragmentation in the knowledge graph.
// It fixes type misclassifications, merges duplicate nodes, and deletes noise.
func NewDefragCmd() *cobra.Command {
	var flagDryRun bool
	var flagGroupID string

	cmd := &cobra.Command{
		Use:   "defrag",
		Short: "Analyze and repair knowledge graph fragmentation",
		Long: `Analyze and repair fragmentation in the knowledge graph.

Scans all nodes and performs three phases:
  1. Fix type misclassifications (e.g., 앨리스 as person → artifact)
  2. Merge duplicate nodes (same normalized name, same type)
  3. Delete noise nodes (foreign_word, common_noun, proper_noun, tech, orphan person)

Use --dry-run to preview changes without applying them.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load("")
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			if cfg.Neo4j.URI == "" {
				return fmt.Errorf("neo4j not configured: set neo4j.uri in config or NEO4J_URI env var")
			}

			password := cfg.Neo4j.Password
			if password == "" {
				password = os.Getenv("NEO4J_PASSWORD")
			}
			if password == "" {
				return fmt.Errorf("neo4j password not set: set NEO4J_PASSWORD env var or neo4j.password in config")
			}

			driver, err := neo4j.NewDriverWithContext(cfg.Neo4j.URI, neo4j.BasicAuth(cfg.Neo4j.Username, password, ""))
			if err != nil {
				return fmt.Errorf("neo4j driver: %w", err)
			}
			defer driver.Close(context.Background())

			report, err := ingest.RunDefrag(driver, flagGroupID, flagDryRun)
			if err != nil {
				return fmt.Errorf("defrag: %w", err)
			}

			// Print report
			fmt.Println()
			fmt.Println("╔══════════════════════════════════════════════════════════╗")
			fmt.Println("║              DEFRAG REPORT                             ║")
			fmt.Println("╚══════════════════════════════════════════════════════════╝")
			fmt.Printf("  Duration: %s\n", report.Duration)
			if flagDryRun {
				fmt.Println("  Mode: DRY RUN — no changes applied")
			}
			fmt.Println()

			fmt.Println("── Phase 1: Type Misclassifications ──")
			if len(report.Phase1TypeFixes) == 0 {
				fmt.Println("  (none)")
			}
			for _, fix := range report.Phase1TypeFixes {
				fmt.Println(fix)
			}
			fmt.Println()

			fmt.Println("── Phase 2: Duplicate Merges ──")
			fmt.Printf("  Total merged: %d groups\n", report.Phase2Merged)
			if len(report.Phase2MergedDetail) > 0 {
				fmt.Println("  Details:")
				for _, d := range report.Phase2MergedDetail {
					fmt.Println(d)
				}
			} else {
				fmt.Println("  (none)")
			}
			fmt.Println()

			fmt.Println("── Phase 3: Noise Cleanup ──")
			fmt.Printf("  Total deleted: %d\n", report.Phase3Deleted)
			for t, c := range report.Phase3DeletedTypes {
				fmt.Printf("    %s: %d\n", t, c)
			}
			if report.Phase3Repaired > 0 {
				fmt.Printf("  Repaired (foreign_word→concept, had edges): %d\n", report.Phase3Repaired)
			}
			if report.Phase3Deleted == 0 {
				fmt.Println("  (none)")
			}
			fmt.Println()

			if len(report.Errors) > 0 {
				fmt.Println("── Errors ──")
				for _, e := range report.Errors {
					fmt.Printf("  ⚠ %s\n", e)
				}
				fmt.Println()
			}

			if flagDryRun {
				fmt.Println("──────────────────────────────────────")
				fmt.Println("  DRY RUN complete. Run without --dry-run to apply.")
			} else {
				fmt.Println("──────────────────────────────────────")
				fmt.Println("  Defrag complete.")
			}

			return nil
		},
	}

	cmd.Flags().BoolVar(&flagDryRun, "dry-run", false, "Preview changes without applying them")
	cmd.Flags().StringVar(&flagGroupID, "group", "default", "Agent group ID for namespace isolation")
	return cmd
}