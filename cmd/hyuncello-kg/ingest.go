package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/chunk"
	"github.com/hyuncello/kg/internal/extract"
	"github.com/hyuncello/kg/internal/ingest"
	"github.com/hyuncello/kg/internal/ingest/kakao"
	"github.com/hyuncello/kg/internal/ingest/linear"
	"github.com/hyuncello/kg/internal/ingest/notion"
	"github.com/hyuncello/kg/internal/ingest/rss"
	"github.com/hyuncello/kg/internal/ingest/slack"
	"github.com/spf13/cobra"
)

// newPipeline creates an IngestPipeline with GraphStore + VectorStore.
// Returns the pipeline, a cleanup function, or an error.
func newPipeline(dbPath string, chunker chunk.SourceChunker) (*ingest.IngestPipeline, func(), error) {
	cfg, err := config.Load("")
	if err != nil {
		return nil, nil, fmt.Errorf("load config: %w", err)
	}
	if dbPath == "" {
		dbPath = cfg.DBPath
	}

	gs, vs, cleanup, err := openStores(cfg, dbPath)
	if err != nil {
		return nil, nil, err
	}

	// Build hybrid extractor (NER+LLM) for single-pass entity+relation extraction
	// NER (GLiNER+Kiwi, local) → LLM (1 call) with NER hints
	var ner ingest.Extractor
	if cfg.LLM.APIBase != "" {
		pe := extract.NewPipelineExtractor(cfg.NER.GlinerURL, cfg.NER.KiwiURL)
		llm := extract.NewLLMExtractor(cfg.LLM.APIBase, cfg.LLM.Model, cfg.LLM.APIKey)
		hybrid := extract.NewHybridExtractor(pe, llm)
		ner = ingest.NewHybridEntityRelationAdapter(hybrid)
	}

	pipeline := ingest.NewIngestPipeline(
		gs, vs, ner,
		chunker,
		ingest.DefaultPipelineConfig(),
	)

	return pipeline, cleanup, nil
}

func newIngestCmd() *cobra.Command {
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

func ingestLinear(ctx context.Context, teamID string, dryRun bool, limit int, dbPath string, incremental bool) error {
	// Read API key from env
	apiKey := os.Getenv("LINEAR_API_KEY")
	if apiKey == "" {
		apiKey = readEnvKeyValue("LINEAR_API_KEY")
	}
	if apiKey == "" {
		return fmt.Errorf("LINEAR_API_KEY not set: export LINEAR_API_KEY or add to ~/.hermes/.env")
	}

	ingester := linear.NewLinearIngester(apiKey, teamID, limit, dryRun)

	// For incremental mode, open GraphStore early to enable watermark tracking
	if incremental && !dryRun {
		cfg, err := config.Load("")
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}
		effectiveDBPath := dbPath
		if effectiveDBPath == "" {
			effectiveDBPath = cfg.DBPath
		}
		gs, cleanup, err := openGraphStoreOnly(cfg, effectiveDBPath)
		if err != nil {
			return fmt.Errorf("open graph store for watermark: %w", err)
		}
		defer cleanup()
		ingester.SetIncremental(gs)
	}

	fmt.Printf("Ingest source: linear\n")
	fmt.Printf("  team:    %s\n", teamID)
	fmt.Printf("  dry-run: %v\n", dryRun)
	fmt.Printf("  incremental: %v\n", incremental)
	fmt.Printf("  limit:   %d\n", limit)
	fmt.Println()

	if dryRun {
		result, err := ingester.Ingest(ctx, nil)
		if err != nil {
			return fmt.Errorf("linear ingest: %w", err)
		}
		printIngestResult(result)
		return nil
	}

	pipeline, cleanup, err := newPipeline(dbPath, chunk.NewLinearChunker())
	if err != nil {
		return err
	}
	defer cleanup()

	result, err := ingester.Ingest(ctx, pipeline)
	if err != nil {
		return fmt.Errorf("linear ingest: %w", err)
	}
	printIngestResult(result)

	return nil
}

func ingestNotion(ctx context.Context, database string, dryRun bool, limit int, dbPath string, incremental bool) error {
	// Read API key from env
	apiKey := os.Getenv("NOTION_API_KEY")
	if apiKey == "" {
		apiKey = readEnvKeyValue("NOTION_API_KEY")
	}
	if apiKey == "" {
		return fmt.Errorf("NOTION_API_KEY not set: export NOTION_API_KEY or add to ~/.hermes/.env")
	}

	// Build database list
	var dbs []string
	if database != "" {
		dbs = []string{database}
	}

	ingester := notion.NewNotionIngester(apiKey, dbs, limit, dryRun)

	// For incremental mode, open GraphStore early to enable watermark tracking
	if incremental && !dryRun {
		cfg, err := config.Load("")
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}
		effectiveDBPath := dbPath
		if effectiveDBPath == "" {
			effectiveDBPath = cfg.DBPath
		}
		gs, cleanup, err := openGraphStoreOnly(cfg, effectiveDBPath)
		if err != nil {
			return fmt.Errorf("open graph store for watermark: %w", err)
		}
		defer cleanup()
		ingester.SetIncremental(gs)
	}

	fmt.Printf("Ingest source: notion\n")
	if len(dbs) > 0 {
		fmt.Printf("  database: %s\n", database)
	} else {
		fmt.Printf("  databases: schedule + review (default)\n")
	}
	fmt.Printf("  dry-run: %v\n", dryRun)
	fmt.Printf("  incremental: %v\n", incremental)
	fmt.Printf("  limit:   %d\n", limit)
	fmt.Println()

	if dryRun {
		result, err := ingester.Ingest(ctx, nil)
		if err != nil {
			return fmt.Errorf("notion ingest: %w", err)
		}
		printNotionIngestResult(result)
		return nil
	}

	pipeline, cleanup, err := newPipeline(dbPath, chunk.NewNotionChunker())
	if err != nil {
		return err
	}
	defer cleanup()

	result, err := ingester.Ingest(ctx, pipeline)
	if err != nil {
		return fmt.Errorf("notion ingest: %w", err)
	}
	printNotionIngestResult(result)

	return nil
}

func printIngestResult(r *linear.IngestResult) {
	fmt.Println()
	fmt.Printf("Ingest complete:\n")
	fmt.Printf("  Team:     fetched=%v\n", r.TeamFetched)
	fmt.Printf("  Issues:   %d\n", r.IssuesFetched)
	fmt.Printf("  Projects: %d\n", r.ProjectsFetched)
	fmt.Printf("  Users:    %d\n", r.UsersFetched)
	fmt.Printf("  Nodes upserted:  %d\n", r.NodesUpserted)
	fmt.Printf("  Edges upserted:  %d\n", r.EdgesUpserted)
}

func ingestSlack(ctx context.Context, channelIDs []string, dryRun bool, limit int, dbPath string, incremental bool, fetchOnly bool, fromRaw string) error {
	// Load config for RawDir
	cfg, err := config.Load("")
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	rawStore := ingest.NewRawStore(cfg.RawDir)

	// ── Mode: from-raw ──
	if fromRaw != "" {
		fmt.Printf("Ingest source: slack (from raw: %s)\n", fromRaw)

		var rawData slack.RawData
		if fromRaw == "latest" {
			if err := rawStore.LoadSourceInto("slack", "", &rawData); err != nil {
				return fmt.Errorf("load raw slack: %w", err)
			}
		} else {
			if err := rawStore.LoadSourceInto("slack", fromRaw, &rawData); err != nil {
				return fmt.Errorf("load raw slack: %w", err)
			}
		}

		fmt.Printf("  fetched_at: %s\n", rawData.FetchedAt)
		fmt.Printf("  channels:   %d\n", len(rawData.Channels))
		totalMsgs := 0
		for _, cm := range rawData.ChannelMsgs {
			totalMsgs += len(cm.Messages)
		}
		fmt.Printf("  messages:   %d\n", totalMsgs)
		fmt.Printf("  dry-run:    %v\n", dryRun)
		fmt.Println()

		ingester := slack.NewIngester("", channelIDs, limit, dryRun)

		if dryRun {
			result, err := ingester.IngestFromRaw(ctx, nil, &rawData)
			if err != nil {
				return fmt.Errorf("slack ingest from raw: %w", err)
			}
			printSlackIngestResult(result)
			return nil
		}

		pipeline, cleanup, err := newPipeline(dbPath, chunk.NewSlackChunker())
		if err != nil {
			return err
		}
		defer cleanup()

		result, err := ingester.IngestFromRaw(ctx, pipeline, &rawData)
		if err != nil {
			return fmt.Errorf("slack ingest from raw: %w", err)
		}
		printSlackIngestResult(result)
		return nil
	}

	// ── Mode: fetch-only ──
	if fetchOnly {
		apiToken := os.Getenv("SLACK_USER_TOKEN")
		if apiToken == "" {
			apiToken = readEnvKeyValue("SLACK_USER_TOKEN")
		}
		if apiToken == "" {
			return fmt.Errorf("SLACK_USER_TOKEN not set")
		}

		ingester := slack.NewIngester(apiToken, channelIDs, limit, true)
		ingester.SetRawStore(rawStore)

		fmt.Printf("Fetch-only: slack\n")
		if len(channelIDs) > 0 {
			fmt.Printf("  channels: %s\n", strings.Join(channelIDs, ", "))
		} else {
			fmt.Printf("  channels: all\n")
		}
		fmt.Printf("  limit:    %d\n", limit)
		fmt.Println()

		rawData, err := ingester.FetchOnly(ctx)
		if err != nil {
			return fmt.Errorf("slack fetch: %w", err)
		}
		fmt.Printf("\nFetch complete:\n")
		fmt.Printf("  channels:  %d\n", len(rawData.Channels))
		fmt.Printf("  users:     %d\n", len(rawData.Users))
		totalMsgs := 0
		for _, cm := range rawData.ChannelMsgs {
			totalMsgs += len(cm.Messages)
		}
		fmt.Printf("  messages:  %d\n", totalMsgs)
		return nil
	}

	// ── Mode: full (fetch + extract) ──
	apiToken := os.Getenv("SLACK_USER_TOKEN")
	if apiToken == "" {
		apiToken = readEnvKeyValue("SLACK_USER_TOKEN")
	}
	if apiToken == "" {
		return fmt.Errorf("SLACK_USER_TOKEN not set: export SLACK_USER_TOKEN or add to ~/.hermes/.env")
	}

	ingester := slack.NewIngester(apiToken, channelIDs, limit, dryRun)
	ingester.SetRawStore(rawStore)

	// For incremental mode, open GraphStore early to enable watermark tracking
	if incremental && !dryRun {
		cfg, err := config.Load("")
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}
		effectiveDBPath := dbPath
		if effectiveDBPath == "" {
			effectiveDBPath = cfg.DBPath
		}
		gs, cleanup, err := openGraphStoreOnly(cfg, effectiveDBPath)
		if err != nil {
			return fmt.Errorf("open graph store for watermark: %w", err)
		}
		defer cleanup()
		ingester.SetIncremental(gs)
	}

	fmt.Printf("Ingest source: slack\n")
	if len(channelIDs) > 0 {
		fmt.Printf("  channels: %s\n", strings.Join(channelIDs, ", "))
	} else {
		fmt.Printf("  channels: all (default)\n")
	}
	fmt.Printf("  dry-run: %v\n", dryRun)
	fmt.Printf("  incremental: %v\n", incremental)
	fmt.Printf("  limit:   %d\n", limit)
	fmt.Println()

	if dryRun {
		result, err := ingester.Ingest(ctx, nil)
		if err != nil {
			return fmt.Errorf("slack ingest: %w", err)
		}
		printSlackIngestResult(result)
		return nil
	}

	pipeline, cleanup, err := newPipeline(dbPath, chunk.NewSlackChunker())
	if err != nil {
		return err
	}
	defer cleanup()

	result, err := ingester.Ingest(ctx, pipeline)
	if err != nil {
		return fmt.Errorf("slack ingest: %w", err)
	}
	printSlackIngestResult(result)

	return nil
}

func printNotionIngestResult(r *notion.NotionIngestResult) {
	fmt.Println()
	fmt.Printf("Ingest complete:\n")
	fmt.Printf("  Schedule pages:  %d\n", r.SchedulePagesFetched)
	fmt.Printf("  Review pages:    %d\n", r.ReviewPagesFetched)
	fmt.Printf("  Nodes upserted:  %d\n", r.NodesUpserted)
	fmt.Printf("  Edges upserted:  %d\n", r.EdgesUpserted)
}

func printSlackIngestResult(r *slack.IngestResult) {
	fmt.Println()
	fmt.Printf("Ingest complete:\n")
	fmt.Printf("  Channels:  %d\n", r.ChannelsFetched)
	fmt.Printf("  Messages:  %d\n", r.MessagesFetched)
	fmt.Printf("  Users:     %d\n", r.UsersFetched)
	fmt.Printf("  Nodes upserted:  %d\n", r.NodesUpserted)
	fmt.Printf("  Edges upserted:  %d\n", r.EdgesUpserted)
}

func ingestKakao(ctx context.Context, chatIDs []string, dryRun bool, limit int, dbPath string, incremental bool) error {
	// Resolve auth from KakaoTalk local DBs
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("get home dir: %w", err)
	}

	fmt.Printf("Ingest source: kakao\n")
	fmt.Printf("  Resolving KakaoTalk auth...\n")

	userID, uuid, dbFiles, err := kakao.ResolveAuth(homeDir)
	if err != nil {
		return fmt.Errorf("kakao auth: %w\n\nInstall KakaoTalk Mac app and log in first: https://www.kakao.com/talk/mac", err)
	}

	if len(chatIDs) > 0 {
		fmt.Printf("  chats:   %s\n", strings.Join(chatIDs, ", "))
	} else {
		fmt.Printf("  chats:   all (default)\n")
	}
	fmt.Printf("  dry-run: %v\n", dryRun)
	fmt.Printf("  incremental: %v\n", incremental)
	fmt.Printf("  limit:   %d\n", limit)
	fmt.Printf("  DB files: %d\n", len(dbFiles))
	fmt.Println()

	ingester := kakao.NewKakaoIngester(userID, uuid, dbFiles, chatIDs, limit, dryRun)

	// For incremental mode, open GraphStore early
	if incremental && !dryRun {
		cfg, err := config.Load("")
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}
		effectiveDBPath := dbPath
		if effectiveDBPath == "" {
			effectiveDBPath = cfg.DBPath
		}
		gs, cleanup, err := openGraphStoreOnly(cfg, effectiveDBPath)
		if err != nil {
			return fmt.Errorf("open graph store for watermark: %w", err)
		}
		defer cleanup()
		ingester.SetIncremental(gs)
	}

	if dryRun {
		result, err := ingester.Ingest(ctx, nil)
		if err != nil {
			return fmt.Errorf("kakao ingest: %w", err)
		}
		printKakaoIngestResult(result)
		return nil
	}

	pipeline, cleanup, err := newPipeline(dbPath, chunk.NewKakaoChunker())
	if err != nil {
		return err
	}
	defer cleanup()

	result, err := ingester.Ingest(ctx, pipeline)
	if err != nil {
		return fmt.Errorf("kakao ingest: %w", err)
	}
	printKakaoIngestResult(result)

	return nil
}

func printKakaoIngestResult(r *kakao.KakaoIngestResult) {
	fmt.Println()
	fmt.Printf("Ingest complete:\n")
	fmt.Printf("  Chats:    %d\n", r.ChatsFetched)
	fmt.Printf("  Messages: %d\n", r.MessagesFetched)
	fmt.Printf("  Users:    %d\n", r.UsersFetched)
	fmt.Printf("  Nodes upserted:  %d\n", r.NodesUpserted)
	fmt.Printf("  Edges upserted:  %d\n", r.EdgesUpserted)
}

func ingestRSS(ctx context.Context, feedURLs []string, opmlURL, devblogURL string, dryRun bool, limit int, dbPath string, incremental bool) error {
	// If no feeds, OPML, or devblog YAML specified, use defaults.
	if len(feedURLs) == 0 && opmlURL == "" && devblogURL == "" {
		feedURLs = []string{
			rss.DefaultGeekNewsRSS,
			rss.DefaultHackerNewsRSS,
			rss.DefaultLobstersRSS,
		}
	}

	ingester := rss.NewRSSIngester(feedURLs, limit, dryRun)
	if opmlURL != "" {
		ingester.SetOPMLURL(opmlURL)
	}
	if devblogURL != "" {
		ingester.SetDevblogYAMLURL(devblogURL)
	}

	// For incremental mode, open GraphStore early to enable watermark tracking
	if incremental && !dryRun {
		cfg, err := config.Load("")
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}
		effectiveDBPath := dbPath
		if effectiveDBPath == "" {
			effectiveDBPath = cfg.DBPath
		}
		gs, cleanup, err := openGraphStoreOnly(cfg, effectiveDBPath)
		if err != nil {
			return fmt.Errorf("open graph store for watermark: %w", err)
		}
		defer cleanup()
		ingester.SetIncremental(gs)
	}

	fmt.Printf("Ingest source: rss\n")
	if len(feedURLs) > 0 {
		fmt.Printf("  feeds:   %d explicit\n", len(feedURLs))
	}
	if opmlURL != "" {
		fmt.Printf("  opml:    %s\n", opmlURL)
	}
	if devblogURL != "" {
		fmt.Printf("  devblog: %s\n", devblogURL)
	}
	fmt.Printf("  dry-run: %v\n", dryRun)
	fmt.Printf("  incremental: %v\n", incremental)
	fmt.Printf("  limit:   %d (per feed)\n", limit)
	fmt.Println()

	if dryRun {
		result, err := ingester.Ingest(ctx, nil)
		if err != nil {
			return fmt.Errorf("rss ingest: %w", err)
		}
		printRSSIngestResult(result)
		return nil
	}

	pipeline, cleanup, err := newPipeline(dbPath, chunk.NewRSSChunker())
	if err != nil {
		return err
	}
	defer cleanup()

	result, err := ingester.Ingest(ctx, pipeline)
	if err != nil {
		return fmt.Errorf("rss ingest: %w", err)
	}
	printRSSIngestResult(result)

	return nil
}

func printRSSIngestResult(r *rss.RSSIngestResult) {
	fmt.Println()
	fmt.Printf("Ingest complete:\n")
	fmt.Printf("  Feeds:   %d\n", r.FeedsFetched)
	fmt.Printf("  Items:   %d\n", r.ItemsFetched)
	fmt.Printf("  Authors: %d\n", r.AuthorsFetched)
	fmt.Printf("  Nodes upserted:  %d\n", r.NodesUpserted)
	fmt.Printf("  Edges upserted:  %d\n", r.EdgesUpserted)
	fmt.Printf("  VDB chunks:      %d\n", r.VDBChunks)
	fmt.Printf("  Errors:          %d\n", r.Errors)
}

// readEnvKeyValue reads a specific key from ~/.hermes/.env
func readEnvKeyValue(key string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(home + "/.hermes/.env")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") || line == "" {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.TrimSpace(parts[0])
		v := strings.TrimSpace(parts[1])
		if k == key {
			return v
		}
	}
	return ""
}

// readEnvFile tries to read LINEAR_API_KEY from ~/.hermes/.env
// Deprecated: use readEnvKeyValue instead
func readEnvFile(existing string) string {
	if existing != "" {
		return existing
	}
	return readEnvKeyValue("LINEAR_API_KEY")
}
