package rss

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/mmcdole/gofeed"
	"github.com/hyuncello/kg/internal/chunk"
	"github.com/hyuncello/kg/internal/ingest"
	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// Default RSS feed sources.
const (
	// Engineering Blogs OPML — 1,000+ company engineering blogs.
	DefaultEngBlogsOPML = "https://raw.githubusercontent.com/kilimchoi/engineering-blogs/master/engineering_blogs.opml"
	// awesome-devblog YAML — Korean company/community dev blogs.
	DefaultDevblogYAML = "https://raw.githubusercontent.com/awesome-devblog/awesome-devblog/master/db_community.yml"
	// GeekNews RSS.
	DefaultGeekNewsRSS = "https://news.hada.io/rss"
	// Hacker News frontpage RSS.
	DefaultHackerNewsRSS = "https://hnrss.org/frontpage"
	// Lobsters RSS.
	DefaultLobstersRSS = "https://lobste.rs/rss"
)

// RSSIngestResult holds counts from an RSS ingest run.
type RSSIngestResult struct {
	FeedsFetched   int
	ItemsFetched   int
	AuthorsFetched int
	NodesUpserted  int
	EdgesUpserted  int
	VDBChunks      int
	Errors         int
}

// RSSIngester fetches RSS/Atom feeds and inserts items into the KG+VDB.
// Structured metadata (feeds, authors, items) → KG directly.
// Item content (title + body) → chunk → VDB+NER in parallel.
type RSSIngester struct {
	client      *RSSClient
	feedURLs    []string // explicit feed URLs to fetch
	opmlURL     string   // OPML URL to fetch feed list from (optional)
	devblogURL  string   // awesome-devblog YAML URL (optional)
	limit       int      // per-feed item limit (0 = all)
	dryRun      bool
	concurrency int      // concurrent feed fetchers
	incremental bool
	graphStore  store.GraphStore
}

// NewRSSIngester creates a new RSSIngester with the given feed URLs.
func NewRSSIngester(feedURLs []string, limit int, dryRun bool) *RSSIngester {
	return &RSSIngester{
		client:      NewRSSClient(),
		feedURLs:    feedURLs,
		limit:       limit,
		dryRun:      dryRun,
		concurrency: 5,
	}
}

// SetOPMLURL configures an OPML URL to fetch additional feed URLs from.
func (r *RSSIngester) SetOPMLURL(url string) {
	r.opmlURL = url
}

// SetDevblogYAMLURL configures an awesome-devblog YAML URL to fetch additional feed URLs from.
func (r *RSSIngester) SetDevblogYAMLURL(url string) {
	r.devblogURL = url
}

// SetConcurrency sets the number of concurrent feed fetchers.
func (r *RSSIngester) SetConcurrency(n int) {
	if n > 0 {
		r.concurrency = n
	}
}

// SetIncremental enables incremental mode with a GraphStore for watermark tracking.
func (r *RSSIngester) SetIncremental(gs store.GraphStore) {
	r.incremental = true
	r.graphStore = gs
}

// Ingest runs the full RSS → KG+VDB pipeline.
func (r *RSSIngester) Ingest(ctx context.Context, pipeline *ingest.IngestPipeline) (*RSSIngestResult, error) {
	result := &RSSIngestResult{}

	// 1. Resolve the full feed URL list.
	feedURLs := r.resolveFeedURLs(ctx, result)
	if len(feedURLs) == 0 {
		return nil, fmt.Errorf("no feed URLs configured (set feedURLs, OPML, or devblog YAML)")
	}
	log.Printf("[rss] Ingesting %d feeds (concurrency=%d)", len(feedURLs), r.concurrency)

	// 2. Fetch all feeds concurrently.
	feeds, errs := r.client.FetchAllFeeds(ctx, feedURLs, r.concurrency)
	result.Errors += len(errs)
	for _, e := range errs {
		log.Printf("[rss] Feed fetch error: %v", e)
	}
	result.FeedsFetched = len(feeds)
	log.Printf("[rss] Fetched %d feeds (%d errors)", len(feeds), len(errs))

	// 3. Build structured nodes (feeds, items, authors) and source docs.
	var structNodes []model.Node
	var structEdges []model.Edge
	var sourceDocs []chunk.SourceDoc
	authorSeen := make(map[string]bool)
	totalItems := 0

	for feedURL, feed := range feeds {
		// Feed node
		structNodes = append(structNodes, MapFeedToNode(feed, feedURL))

		// Feed → author edges
		structEdges = append(structEdges, BuildFeedEdges(feed, feedURL)...)

		// Collect unique authors as nodes
		for _, item := range feed.Items {
			for _, author := range feedItemAuthors(item) {
				if !authorSeen[author] {
					structNodes = append(structNodes, MapAuthorToNode(author))
					authorSeen[author] = true
				}
			}
		}

		// Item nodes + edges + source docs
		items := feed.Items
		if r.limit > 0 && len(items) > r.limit {
			items = items[:r.limit]
		}
		for _, item := range items {
			// Skip items with no title and no content
			if item.Title == "" && rssContentText(item) == "" {
				continue
			}

			structNodes = append(structNodes, MapFeedItemToNode(item, feedURL))
			structEdges = append(structEdges, BuildFeedItemEdges(item, feedURL)...)

			// Build source doc for chunking → VDB+KG pipeline
			content := buildItemContent(item)
			if strings.TrimSpace(content) == "" {
				continue
			}
			itemID := rssItemID(item)
			sourceURI := item.Link
			if sourceURI == "" {
				sourceURI = feedURL
			}
			sourceDocs = append(sourceDocs, chunk.SourceDoc{
				ID:        itemID,
				Content:   content,
				Timestamp: rssPublishedEpoch(item),
				Meta: map[string]string{
					"title":      item.Title,
					"source_uri": sourceURI,
					"feed_url":   feedURL,
					"author":     strings.Join(feedItemAuthors(item), ", "),
				},
			})
			totalItems++
		}
	}

	result.ItemsFetched = totalItems
	result.AuthorsFetched = len(authorSeen)
	log.Printf("[rss] %d items, %d structured nodes, %d edges, %d source docs",
		totalItems, len(structNodes), len(structEdges), len(sourceDocs))

	// 4. Dry-run check.
	if r.dryRun {
		log.Printf("[rss] Dry-run mode: skipping DB writes")
		result.NodesUpserted = len(structNodes)
		result.EdgesUpserted = len(structEdges)
		return result, nil
	}

	// 5. Upsert structured metadata directly to KG.
	nodesUpserted, edgesUpserted, err := pipeline.UpsertStructuredNodes(ctx, structNodes, structEdges)
	if err != nil {
		log.Printf("[rss] Error upserting structured nodes: %v", err)
	}
	result.NodesUpserted = nodesUpserted
	result.EdgesUpserted = edgesUpserted
	log.Printf("[rss] Upserted %d structured nodes, %d edges", nodesUpserted, edgesUpserted)

	// Update watermark for incremental tracking.
	if r.incremental && r.graphStore != nil {
		wm := fmt.Sprintf("%d", time.Now().Unix())
		if err := r.graphStore.SetWatermark("rss", "all", wm); err != nil {
			log.Printf("[rss] Warning: could not set watermark: %v", err)
		} else {
			log.Printf("[rss] Updated watermark: %s", wm)
		}
	}

	// 6. Chunk item content → VDB + NER pipeline.
	if len(sourceDocs) > 0 && pipeline.Chunk != nil {
		chunks, err := pipeline.Chunk.Chunk(ctx, "rss", sourceDocs)
		if err != nil {
			log.Printf("[rss] Error chunking source docs: %v", err)
		} else if len(chunks) > 0 {
			vdbCount, nerNodes, nerEdges, err := pipeline.ProcessChunks(ctx, chunks)
			if err != nil {
				log.Printf("[rss] Error in chunk pipeline: %v", err)
			}
			log.Printf("[rss] Chunk pipeline: %d VDB, %d NER nodes, %d NER edges",
				vdbCount, nerNodes, nerEdges)
			result.VDBChunks = vdbCount
			result.NodesUpserted += nerNodes
			result.EdgesUpserted += nerEdges
		}
	}

	return result, nil
}

// resolveFeedURLs builds the full list of feed URLs from explicit URLs,
// OPML, and devblog YAML sources.
func (r *RSSIngester) resolveFeedURLs(ctx context.Context, result *RSSIngestResult) []string {
	urlSet := make(map[string]bool)
	var urls []string

	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" || urlSet[u] {
			return
		}
		urlSet[u] = true
		urls = append(urls, u)
	}

	// Explicit feed URLs
	for _, u := range r.feedURLs {
		add(u)
	}

	// OPML
	if r.opmlURL != "" {
		opmlURLs, err := r.client.FetchOPML(ctx, r.opmlURL)
		if err != nil {
			log.Printf("[rss] OPML fetch error: %v", err)
			result.Errors++
		} else {
			log.Printf("[rss] OPML yielded %d feed URLs", len(opmlURLs))
			for _, u := range opmlURLs {
				add(u)
			}
		}
	}

	// Devblog YAML
	if r.devblogURL != "" {
		yamlURLs, err := r.client.FetchDevblogYAML(ctx, r.devblogURL)
		if err != nil {
			log.Printf("[rss] Devblog YAML fetch error: %v", err)
			result.Errors++
		} else {
			log.Printf("[rss] Devblog YAML yielded %d feed URLs", len(yamlURLs))
			for _, u := range yamlURLs {
				add(u)
			}
		}
	}

	return urls
}

// buildItemContent combines the item title and body text into a single content string.
func buildItemContent(item *gofeed.Item) string {
	var parts []string
	if item.Title != "" {
		parts = append(parts, item.Title)
	}
	body := rssContentText(item)
	if body != "" {
		parts = append(parts, body)
	}
	return strings.Join(parts, "\n\n")
}

// Ensure model.Node/Edge types are used (compile-time check)
var _ model.Node
var _ model.Edge
