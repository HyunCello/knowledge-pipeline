package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/extract"
	"github.com/spf13/cobra"
	"github.com/hyuncello/kg/internal/textutil"
)

func NewExtractCmd() *cobra.Command {
	var (
		flagJSON       bool
		flagGleaning   int
		flagExtractMode string
	)

	cmd := &cobra.Command{
		Use:   "extract [text]",
		Short: "Extract entities from text (LLM, NER pipeline, or hybrid)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			text := args[0]
			cfg, err := config.Load("")
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}

			var result *extract.ExtractResult

			switch flagExtractMode {
			case "ner":
				// NER pipeline only (GLiNER + Kiwi, 2-tier, local)
				pe := extract.NewPipelineExtractor(cfg.NER.GlinerURL, cfg.NER.KiwiURL)
				result, err = pe.Extract(text)

			case "hybrid":
				// NER + LLM hybrid (NER hints → LLM 1 call)
				pe := extract.NewPipelineExtractor(cfg.NER.GlinerURL, cfg.NER.KiwiURL)
				llm := extract.NewLLMExtractor(cfg.LLM.APIBase, cfg.LLM.Model, cfg.LLM.APIKey)
				if flagGleaning > 0 {
					n := flagGleaning
					if n > 3 {
						n = 3
					}
					llm.SetMaxGleaning(n)
				}
				kiwi := extract.NewKiwiExtractor(cfg.NER.KiwiURL)
				hybrid := extract.NewHybridExtractor(pe, llm, kiwi)
				result, err = hybrid.ExtractEntitiesAndRelations(text)

			default:
				// LLM extraction (default)
				ext := extract.NewLLMExtractor(cfg.LLM.APIBase, cfg.LLM.Model, cfg.LLM.APIKey)
				if flagGleaning > 0 {
					n := flagGleaning
					if n > 3 {
						n = 3
					}
					ext.SetMaxGleaning(n)
				}
				result, err = ext.Extract(text)
			}

			if err != nil {
				return fmt.Errorf("extract: %w", err)
			}

			if flagJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(result)
			}

			fmt.Printf("Extracted %d entities (method=%s)\n", result.Count, result.Method)
			for i, e := range result.Entities {
				fmt.Printf("%d. [%s] %s — %s\n", i+1, e.Type, e.Name, textutil.Truncate(e.Description, 80))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&flagJSON, "json", false, "Output as JSON to stdout")
	cmd.Flags().IntVar(&flagGleaning, "gleaning", 0, "Max gleaning iterations (0=disabled, max 3)")
	cmd.Flags().StringVar(&flagExtractMode, "mode", "llm", "Extraction mode: llm (default) | ner (GLiNER+Kiwi) | hybrid (NER+LLM)")

	return cmd
}
