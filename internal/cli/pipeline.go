package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/chunk"
	"github.com/hyuncello/kg/internal/extract"
	"github.com/hyuncello/kg/internal/ingest"
	"github.com/hyuncello/kg/internal/ingest/linear"
	"github.com/spf13/cobra"
	"github.com/hyuncello/kg/internal/storeinit"
)

// newPipeline creates an IngestPipeline with GraphStore + VectorStore.
// Returns the pipeline, a cleanup function, or an error.
func NewPipeline(dbPath string, chunker chunk.SourceChunker) (*ingest.IngestPipeline, func(), error) {
	cfg, err := config.Load("")
	if err != nil {
		return nil, nil, fmt.Errorf("load config: %w", err)
	}
	if dbPath == "" {
		dbPath = cfg.DBPath
	}

	gs, vs, cleanup, err := storeinit.OpenStores(cfg, dbPath)
	if err != nil {
		return nil, nil, err
	}

	// Build hybrid extractor (NER+LLM) for single-pass entity+relation extraction
	// NER (GLiNER+Kiwi, local) → LLM (1 call) with NER hints
	var ner ingest.Extractor
	if cfg.LLM.APIBase != "" {
		pe := extract.NewPipelineExtractor(cfg.NER.GlinerURL, cfg.NER.KiwiURL)
		llm := extract.NewLLMExtractor(cfg.LLM.APIBase, cfg.LLM.Model, cfg.LLM.APIKey)
		kiwi := extract.NewKiwiExtractor(cfg.NER.KiwiURL)
		hybrid := extract.NewHybridExtractor(pe, llm, kiwi)
		hybrid.SetDisable2ndLLM(cfg.NER.Disable2ndLLM)
		ner = ingest.NewHybridEntityRelationAdapter(hybrid)
	}

	// Build pipeline config from YAML, falling back to defaults
	pipelineCfg := ingest.DefaultPipelineConfig()
	if cfg.NER.Concurrency > 0 {
		pipelineCfg.NERConcurrency = cfg.NER.Concurrency
	}

	pipeline := ingest.NewIngestPipeline(
		gs, vs, ner,
		chunker,
		pipelineCfg,
	)

	return pipeline, cleanup, nil
}

func NewIngestCmd() *cobra.Command {
	var (
		flagIngestSrc   string
		flagTeam        string
		flagDatabase    string
		flagChannel     string
		flagDryRun      bool
		flagLimit       int
		flagDBPath      string
		flagIncremental bool
		flagTemplateDir string
		flagFeed        string
		flagOPML        string
		flagDevblog     string
		flagFetchOnly   bool
		flagFromRaw     string
	)

	cmd := &cobra.Command{
		Use:   "ingest",
		Short: "Ingest external data into KG (Linear, Notion, Slack, RSS)",
		RunE: func(cmd *cobra.Command, args []string) error {
			source := flagIngestSrc
			// Allow positional arg as source: "ingest slack" == "ingest --source slack"
			if source == "linear" && len(args) > 0 {
				source = args[0]
			}
			if source == "" {
				source = "linear"
			}

			// Load templates from --template-dir (or config default) and log
			// which template applies to the selected source. Templates are
			// additive configuration — they do not change existing chunker
			// behavior, but make chunking/metadata rules visible & editable.
			tmplDir := flagTemplateDir
			if tmplDir == "" {
				if cfg, err := config.Load(""); err == nil && cfg.TemplatesDir != "" {
					tmplDir = cfg.TemplatesDir
				}
			}
			if tmplDir == "" {
				tmplDir = expandHomeDefault("~/.hermes/plugins/hyuncello_kg/templates")
			}
			registry, err := ingest.LoadTemplates(tmplDir)
			if err != nil {
				return fmt.Errorf("load templates: %w", err)
			}
			if tmpl := registry.GetTemplate(source); tmpl != nil {
				fmt.Printf("Template: %s (source=%s, chunk_size=%d, chunk_overlap=%d, fields=%d, hints=%d)\n",
					tmpl.Name, tmpl.Source, tmpl.ChunkSize, tmpl.ChunkOverlap,
					len(tmpl.Metadata.Fields), len(tmpl.EntityHints))
			} else {
				fmt.Printf("Template: none for source %q (using built-in chunker defaults)\n", source)
			}

			switch source {
			case "linear":
				return ingestLinear(cmd.Context(), flagTeam, flagDryRun, flagLimit, flagDBPath, flagIncremental)
			case "notion":
				return ingestNotion(cmd.Context(), flagDatabase, flagDryRun, flagLimit, flagDBPath, flagIncremental)
			case "slack":
				channelIDs := parseCommaList(flagChannel)
				return ingestSlack(cmd.Context(), channelIDs, flagDryRun, flagLimit, flagDBPath, flagIncremental, flagFetchOnly, flagFromRaw)
			case "kakao":
				chatIDs := parseCommaList(flagChannel)
				return ingestKakao(cmd.Context(), chatIDs, flagDryRun, flagLimit, flagDBPath, flagIncremental)
			case "rss":
				feedURLs := parseCommaList(flagFeed)
				return ingestRSS(cmd.Context(), feedURLs, flagOPML, flagDevblog, flagDryRun, flagLimit, flagDBPath, flagIncremental)
			default:
				return fmt.Errorf("source %q not yet implemented", source)
			}
		},
	}

	cmd.Flags().StringVar(&flagIngestSrc, "source", "linear", "Data source: linear|notion|slack|kakao|rss")
	cmd.Flags().StringVar(&flagTeam, "team", linear.DefaultTeamID, "Linear team ID")
	cmd.Flags().StringVar(&flagDatabase, "database", "", "Notion database ID (default: both schedule and review DBs)")
	cmd.Flags().StringVar(&flagChannel, "channel", "", "Slack channel IDs (comma-separated, empty = all)")
	cmd.Flags().BoolVar(&flagDryRun, "dry-run", false, "Fetch data only, do not write to DB")
	cmd.Flags().IntVar(&flagLimit, "limit", 0, "Limit number of items to fetch (0 = all)")
	cmd.Flags().StringVar(&flagDBPath, "db", "", "Override DuckDB path")
	cmd.Flags().BoolVar(&flagIncremental, "incremental", false, "Only fetch new data since last ingest (uses watermarks)")
	cmd.Flags().StringVar(&flagTemplateDir, "template-dir", "", "Directory of YAML source templates (default: ~/.hermes/plugins/hyuncello_kg/templates)")
	cmd.Flags().StringVar(&flagFeed, "feed", "", "RSS feed URLs (comma-separated)")
	cmd.Flags().StringVar(&flagOPML, "opml", "", "OPML URL to fetch RSS feed URLs from (e.g. engineering-blogs OPML)")
	cmd.Flags().StringVar(&flagDevblog, "devblog-yaml", "", "awesome-devblog YAML URL to fetch RSS feed URLs from")
	cmd.Flags().BoolVar(&flagFetchOnly, "fetch-only", false, "Fetch raw data and save to disk, no extraction/DB writes")
	cmd.Flags().StringVar(&flagFromRaw, "from-raw", "", "Ingest from saved raw data (timestamp or 'latest', no API calls)")

	return cmd
}

// expandHomeDefault expands a ~-prefixed path to the home directory.
// Used for the template-dir default when config is unavailable.
func expandHomeDefault(path string) string {
	if len(path) > 0 && path[0] == '~' {
		home, err := os.UserHomeDir()
		if err == nil {
			return home + path[1:]
		}
	}
	return path
}

// parseCommaList splits a comma-separated string into a trimmed slice.
// Empty string returns nil.
func parseCommaList(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	var result []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}
