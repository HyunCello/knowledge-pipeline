package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/model"
	"github.com/spf13/cobra"
	"github.com/hyuncello/kg/internal/storeinit"
)

func NewInsertCmd() *cobra.Command {
	var (
		flagJSON         bool
		flagDBPath       string
		flagInsType      string
		flagInsDesc      string
		flagInsSource    string
		flagInsRelSource string
		flagInsRelTarget string
		flagInsRelType   string
		flagInsConfidence float64
	)

	cmd := &cobra.Command{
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

			gs, cleanup, err := storeinit.OpenGraphStoreOnly(cfg, dbPath)
			if err != nil {
				return err
			}
			defer cleanup()

			// --- Upsert node ---
			node := &model.Node{
				NodeID:      entityName,
				Name:        entityName,
				EntityType:  flagInsType,
				Description: flagInsDesc,
				Source:      flagInsSource,
				Confidence:  flagInsConfidence,
				Rank:        "normal",
				CreatedBy:   "hyuncello-kg-cli",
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
	cmd.Flags().BoolVar(&flagJSON, "json", false, "Output as JSON to stdout")
	cmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")
	cmd.Flags().StringVar(&flagInsType, "type", "", "Entity type (person/organization/tech/concept...)")
	cmd.Flags().StringVar(&flagInsDesc, "desc", "", "Entity description")
	cmd.Flags().StringVar(&flagInsSource, "source", "", "Data source (slack/linear/notion/manual...)")
	cmd.Flags().StringVar(&flagInsRelSource, "rel-source", "", "Relation source entity (for edge)")
	cmd.Flags().StringVar(&flagInsRelTarget, "rel-target", "", "Relation target entity (for edge)")
	cmd.Flags().StringVar(&flagInsRelType, "rel-type", "", "Relation type (for edge)")
	cmd.Flags().Float64Var(&flagInsConfidence, "confidence", 0.5, "Confidence score (0.0-1.0)")

	return cmd
}
