package notion

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/hyuncello/kg/internal/chunk"
	"github.com/hyuncello/kg/internal/ingest"
	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// Default 조회 DB and 종료 DB IDs
const (
	DefaultNotionScheduleDB = "3568891f-92a7-8043-85c2-d5796c1e7f62"
	DefaultNotionReviewDB   = "35a8891f-92a7-802b-b5ff-fe572b661370"
)

// NotionIngestResult holds counts from a Notion ingest run.
type NotionIngestResult struct {
	SchedulePagesFetched int
	ReviewPagesFetched   int
	NodesUpserted        int
	EdgesUpserted        int
	VDBChunks            int
}

// NotionIngester fetches data from Notion and inserts it into the KG+VDB.
type NotionIngester struct {
	client      *NotionClient
	dbs         []string // database IDs to ingest
	limit       int
	dryRun      bool
	incremental bool
	graphStore  store.GraphStore
}

// NewNotionIngester creates a new NotionIngester.
func NewNotionIngester(apiKey string, dbs []string, limit int, dryRun bool) *NotionIngester {
	return &NotionIngester{
		client: NewNotionClient(apiKey),
		dbs:    dbs,
		limit:  limit,
		dryRun: dryRun,
	}
}

// SetIncremental enables incremental mode with a GraphStore for watermark tracking.
func (ni *NotionIngester) SetIncremental(gs store.GraphStore) {
	ni.incremental = true
	ni.graphStore = gs
}

// Ingest runs the full Notion → KG+VDB pipeline.
// Structured metadata (databases, pages, persons) → KG directly.
// Page content → chunk → VDB+NER in parallel.
func (ni *NotionIngester) Ingest(ctx context.Context, pipeline *ingest.IngestPipeline) (*NotionIngestResult, error) {
	result := &NotionIngestResult{}

	// Default to both DBs if none specified
	if len(ni.dbs) == 0 {
		ni.dbs = []string{DefaultNotionScheduleDB, DefaultNotionReviewDB}
	}

	// Fetch pages from all specified databases
	var allPages []NotionPage
	for _, dbID := range ni.dbs {
		log.Printf("[notion] Querying database %s...", dbID[:8]+"...")
		pages, err := ni.client.QueryDatabase(ctx, dbID, ni.limit)
		if err != nil {
			return nil, fmt.Errorf("query database %s: %w", dbID[:8]+"...", err)
		}
		log.Printf("[notion] Fetched %d pages from DB %s...", len(pages), dbID[:8]+"...")

		if dbID == DefaultNotionScheduleDB {
			result.SchedulePagesFetched = len(pages)
		} else if dbID == DefaultNotionReviewDB {
			result.ReviewPagesFetched = len(pages)
		}

		allPages = append(allPages, pages...)
	}

	log.Printf("[notion] Total pages fetched: %d", len(allPages))

	// Build structured nodes (databases, pages, persons)
	var structNodes []model.Node
	var structEdges []model.Edge
	personSeen := make(map[string]bool)

	// Create database nodes
	for _, dbID := range ni.dbs {
		db := NotionDatabase{
			ID:  dbID,
			URL: fmt.Sprintf("https://www.notion.so/%s", dbID[:8]),
		}
		structNodes = append(structNodes, MapDatabaseToNode(db))
	}

	// Create page nodes and person nodes
	for _, page := range allPages {
		structNodes = append(structNodes, MapPageToNode(page))

		personNodes := BuildPersonNodes(page)
		for _, pn := range personNodes {
			if !personSeen[pn.NodeID] {
				structNodes = append(structNodes, pn)
				personSeen[pn.NodeID] = true
			}
		}
	}

	// Build structured edges
	for _, page := range allPages {
		structEdges = append(structEdges, BuildPageEdges(page)...)
	}

	// Build source docs from page properties + block content for chunking (VDB)
	var sourceDocs []chunk.SourceDoc
	for _, page := range allPages {
		title := getTitle(page)
		if title == "" {
			continue
		}

		// Fetch page block content
		var contentParts []string
		contentParts = append(contentParts, title)

		blocks, err := ni.client.GetBlockChildren(ctx, page.ID, 200)
		if err != nil {
			log.Printf("[notion] Warning: could not fetch blocks for page %s: %v", page.ID[:8], err)
		} else {
			for _, b := range blocks {
				// Extract text from block based on type
				if text := extractBlockText(b); text != "" {
					contentParts = append(contentParts, text)
				}
			}
		}

		content := strings.Join(contentParts, "\n\n")
		sourceDocs = append(sourceDocs, chunk.SourceDoc{
			ID:      page.ID,
			Content: content,
			Meta: map[string]string{
				"title":      title,
				"source_uri": page.URL,
			},
		})
	}

	log.Printf("[notion] Generated %d structured nodes, %d edges, %d source docs",
		len(structNodes), len(structEdges), len(sourceDocs))

	if ni.dryRun {
		log.Printf("[notion] Dry-run mode: skipping DB writes")
		result.NodesUpserted = len(structNodes)
		result.EdgesUpserted = len(structEdges)
		return result, nil
	}

	// Upsert structured metadata directly to KG
	nodesUpserted, edgesUpserted, err := pipeline.UpsertStructuredNodes(ctx, structNodes, structEdges)
	if err != nil {
		log.Printf("[notion] Error upserting structured nodes: %v", err)
	}
	result.NodesUpserted = nodesUpserted
	result.EdgesUpserted = edgesUpserted
	log.Printf("[notion] Upserted %d structured nodes, %d edges", nodesUpserted, edgesUpserted)

	// Update watermark for each database for incremental tracking
	if ni.incremental && ni.graphStore != nil {
		wm := fmt.Sprintf("%d", time.Now().Unix())
		for _, dbID := range ni.dbs {
			if err := ni.graphStore.SetWatermark("notion", dbID, wm); err != nil {
				log.Printf("[notion] Warning: could not set watermark for %s: %v", dbID[:8]+"...", err)
			} else {
				log.Printf("[notion] Updated watermark for DB %s: %s", dbID[:8]+"...", wm)
			}
		}
	}

	// Chunk page content → VDB + NER pipeline
	if len(sourceDocs) > 0 && pipeline.Chunk != nil {
		chunks, err := pipeline.Chunk.Chunk(ctx, "notion", sourceDocs)
		if err != nil {
			log.Printf("[notion] Error chunking source docs: %v", err)
		} else if len(chunks) > 0 {
			vdbCount, nerNodes, nerEdges, err := pipeline.ProcessChunks(ctx, chunks)
			if err != nil {
				log.Printf("[notion] Error in chunk pipeline: %v", err)
			}
			log.Printf("[notion] Chunk pipeline: %d VDB, %d NER nodes, %d NER edges",
				vdbCount, nerNodes, nerEdges)
			result.VDBChunks = vdbCount
			result.NodesUpserted += nerNodes
			result.EdgesUpserted += nerEdges
		}
	}

	return result, nil
}

// extractBlockText extracts plain text from a Notion block.
// Notion API returns block content under a key matching the block type,
// e.g. {"type": "paragraph", "paragraph": {"rich_text": [...]}}
// Since our struct flattens rich_text, we use that. For types without
// rich_text (like divider, table_of_contents), return empty.
func extractBlockText(b NotionBlock) string {
	// Rich text blocks: paragraph, heading_1/2/3, bulleted_list_item, numbered_list_item, toggle, quote, callout
	if len(b.RichText) > 0 {
		var parts []string
		for _, rt := range b.RichText {
			if rt.PlainText != "" {
				parts = append(parts, rt.PlainText)
			}
		}
		return strings.Join(parts, "")
	}
	// Caption-only blocks (image, embed, etc.)
	if len(b.Caption) > 0 {
		var parts []string
		for _, rt := range b.Caption {
			if rt.PlainText != "" {
				parts = append(parts, rt.PlainText)
			}
		}
		return strings.Join(parts, "")
	}
	// Code blocks, etc. may have plain_text
	if b.PlainText != "" {
		return b.PlainText
	}
	return ""
}
