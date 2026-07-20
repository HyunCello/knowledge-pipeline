package cli

import (
	"fmt"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/extract"
	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/storeinit"
	"github.com/spf13/cobra"
)

// batchNamespace is the UUID namespace for deterministic batch-extracted entity IDs.
// Using name-based deterministic IDs prevents the id="" overwrite bug where all
// entities from a chunk would MERGE into a single node.
var batchNamespace = uuid.MustParse("6ba7b811-9dad-11d1-80b4-00c04fd430c8") // DNS namespace

// batchNodeID generates a deterministic node ID for a batch-extracted entity.
// Same name → same ID → MERGE updates instead of overwriting.
func batchNodeID(name string) string {
	return uuid.NewSHA1(batchNamespace, []byte("batch-extract:"+name)).String()
}

// batchEdgeID generates a deterministic edge ID for a batch-extracted relation.
func batchEdgeID(sourceID, relation, targetID string) string {
	return uuid.NewSHA1(batchNamespace, []byte(fmt.Sprintf("edge:%s:%s:%s", sourceID, relation, targetID))).String()
}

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
			totalEntities, totalRelations := 0, 0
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

				// Upsert entities as nodes (name-based deterministic ID)
				// Build name→ID map for relation edge creation
				entityIDs := make(map[string]string, len(result.Entities))
				for _, e := range result.Entities {
					nodeID := batchNodeID(e.Name)
					entityIDs[e.Name] = nodeID
					node := &model.Node{
						NodeID:      nodeID,
						Name:        e.Name,
						Description: e.Description,
						EntityType:  e.Type,
						Source:      "batch-extract",
						Confidence:  e.Confidence,
					}
					if _, err := gs.UpsertNode(node); err != nil {
						fmt.Fprintf(os.Stderr, "  [WARN] upsert node %s: %v\n", e.Name, err)
					} else {
						totalEntities++
					}
				}

				// Upsert relations as edges
				for _, r := range result.Relations {
					srcID, ok := entityIDs[r.Subject]
					if !ok {
						// Entity not in this batch — generate ID by name for consistency
						srcID = batchNodeID(r.Subject)
					}
					tgtID, ok := entityIDs[r.Object]
					if !ok {
						tgtID = batchNodeID(r.Object)
					}
					edge := &model.Edge{
						EdgeID:      batchEdgeID(srcID, r.Predicate, tgtID),
						SourceID:    srcID,
						TargetID:    tgtID,
						Relation:    r.Predicate,
						Description: r.Description,
						Source:      "batch-extract",
						Confidence:  r.Confidence,
					}
					if _, err := gs.UpsertEdge(edge); err != nil {
						fmt.Fprintf(os.Stderr, "  [WARN] upsert edge %s--%s--> %s: %v\n", r.Subject, r.Predicate, r.Object, err)
					} else {
						totalRelations++
					}
				}

				// Mark as processed
				if err := vs.SetChunkStatus(chunkID, "processed"); err != nil {
					fmt.Fprintf(os.Stderr, "  [WARN] set status for %s: %v\n", chunkID, err)
				} else {
					processed++
				}
			}

			fmt.Fprintf(os.Stderr, "Done: %d processed, %d failed, %d entities extracted, %d relations extracted (%s)\n",
				processed, failed, totalEntities, totalRelations, time.Now().Format("15:04:05"))
			return nil
		},
	}

	cmd.Flags().IntVar(&flagLimit, "limit", 50, "Max chunks to process per run")
	cmd.Flags().StringVar(&flagMode, "mode", "hybrid", "Extraction mode: hybrid (default) | ner")
	cmd.Flags().BoolVar(&flagDryRun, "dry-run", false, "List queued chunks without extracting")

	return cmd
}
