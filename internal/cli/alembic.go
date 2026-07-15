package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/extract"
	"github.com/hyuncello/kg/internal/model"
	"github.com/spf13/cobra"
	"github.com/hyuncello/kg/internal/storeinit"
)

func NewAlembicCmd() *cobra.Command {
	var (
		flagJSON   bool
		flagDBPath string
	)

	cmd := &cobra.Command{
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
			kiwi := extract.NewKiwiExtractor(cfg.NER.KiwiURL)
			hybrid := extract.NewHybridExtractor(pe, llm, kiwi)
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
			gs, cleanup, err := storeinit.OpenGraphStoreOnly(cfg, dbPath)
			if err != nil {
				return err
			}
			defer cleanup()

			inserted := 0
			updated := 0
			for _, e := range extResult.Entities {
				node := &model.Node{
					NodeID:      e.Name,
					Name:        e.Name,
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
					EdgeID:      fmt.Sprintf("%s|%s|%s", rel.Subject, rel.Predicate, rel.Object),
					SourceID:    rel.Subject,
					TargetID:    rel.Object,
					Relation:    rel.Predicate,
					Description: rel.Description,
					Confidence:  rel.Confidence,
					Source:      "hermes",
					Rank:        "normal",
					CreatedBy:   "hermes",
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
	cmd.Flags().BoolVar(&flagJSON, "json", false, "Output as JSON to stdout")
	cmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")

	return cmd
}
