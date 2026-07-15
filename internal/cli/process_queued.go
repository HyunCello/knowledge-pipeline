package cli

import (
	"fmt"
	"os"
	"time"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/extract"
	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/storeinit"
	"github.com/spf13/cobra"
)

// NewProcessQueuedCmd creates the `process-queued` command:
// Fetches chunks with status=queued from VDB, runs NER+LLM extraction,
// upserts entities/relations into KG, and marks chunks as processed.
//
// This is Tier 3 of the 3-tier pipeline:
//   Tier 1: create_chunk (MCP tool) → status=pending
//   Tier 2: chunk evaluator (goroutine) → status=queued/skipped
//   Tier 3: process-queued (this command, cron) → status=processed
func NewProcessQueuedCmd() *cobra.Command {
	var (
		flagLimit  int
		flagMode   string
		flagDryRun bool
	)

	cmd := &cobra.Command{
		Use:   "process-queued",
		Short: "Extract entities from queued chunks and insert into KG (Tier 3 batch pipeline)",
		Long: `Fetch chunks with status=queued, run NER+LLM extraction,
upsert entities/relations into KG, and mark chunks as processed.

This is the batch extraction step of the 3-tier pipeline.
Run via cron every 10 minutes.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load("")
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}

			gs, vs, cleanup, err := storeinit.OpenStores(cfg, cfg.DBPath)
			if err != nil {
				return err
			}
			defer cleanup()

			// Get queued chunks
			chunkIDs, err := vs.GetChunksByStatus("queued", flagLimit)
			if err != nil {
				return fmt.Errorf("get queued chunks: %w", err)
			}

			if len(chunkIDs) == 0 {
				fmt.Println("No queued chunks to process.")
				return nil
			}

			fmt.Fprintf(os.Stderr, "Processing %d queued chunks (mode=%s, dryRun=%v)\n", len(chunkIDs), flagMode, flagDryRun)

			// Build extractor
			var extractor extract.Extractor
			if flagMode == "ner" {
				pe := extract.NewPipelineExtractor(cfg.NER.GlinerURL, cfg.NER.KiwiURL)
				extractor = pe
			} else {
				// hybrid (default for batch)
				pe := extract.NewPipelineExtractor(cfg.NER.GlinerURL, cfg.NER.KiwiURL)
				llm := extract.NewLLMExtractor(cfg.LLM.APIBase, cfg.LLM.Model, cfg.LLM.APIKey)
				kiwi := extract.NewKiwiExtractor(cfg.NER.KiwiURL)
				extractor = extract.NewHybridExtractor(pe, llm, kiwi)
			}

			processed, failed := 0, 0
			for _, chunkID := range chunkIDs {
				content, err := vs.GetChunkContent(chunkID)
				if err != nil {
					fmt.Fprintf(os.Stderr, "  [FAIL] get content %s: %v\n", chunkID, err)
					failed++
					continue
				}

				if flagDryRun {
					fmt.Printf("  [DRY] %s: %d chars\n", chunkID, len(content))
					continue
				}

				// Extract entities + relations
				result, err := extractor.Extract(content)
				if err != nil {
					fmt.Fprintf(os.Stderr, "  [FAIL] extract %s: %v\n", chunkID, err)
					failed++
					continue
				}

				// Upsert entities as nodes
				for _, e := range result.Entities {
					node := &model.Node{
						NodeID:      "", // let store generate or use name-based ID
						Name:        e.Name,
						Description: e.Description,
						EntityType:  e.Type,
						Source:      "batch-extract",
						Confidence:  e.Confidence,
					}
					if _, err := gs.UpsertNode(node); err != nil {
						fmt.Fprintf(os.Stderr, "  [WARN] upsert node %s: %v\n", e.Name, err)
					}
				}

				// Mark as processed
				if err := vs.SetChunkStatus(chunkID, "processed"); err != nil {
					fmt.Fprintf(os.Stderr, "  [WARN] set status for %s: %v\n", chunkID, err)
				} else {
					processed++
				}
			}

			fmt.Fprintf(os.Stderr, "Done: %d processed, %d failed, %d entities extracted (%s)\n",
				processed, failed, 0, time.Now().Format("15:04:05"))
			return nil
		},
	}

	cmd.Flags().IntVar(&flagLimit, "limit", 50, "Max chunks to process per run")
	cmd.Flags().StringVar(&flagMode, "mode", "hybrid", "Extraction mode: hybrid (default) | ner")
	cmd.Flags().BoolVar(&flagDryRun, "dry-run", false, "List queued chunks without extracting")

	return cmd
}
